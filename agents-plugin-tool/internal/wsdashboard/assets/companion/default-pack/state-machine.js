// Default companion state machine (v3 Single Authority).
//
// Contract: export function update(dtMs, events, ctx) -> MixerUpdate | null | undefined
//
// Design principles:
//   1. Brain-first priority: whenever Companion Brain is actively working
//      (`brain:phase` next === "working" or `ctx.brain.phase === "working"`),
//      the companion holds the phone (`phone_hold` -> `phone_browse`/`phone_typing`)
//      and is never interrupted by workspace lead, session switch, or idle routines.
//   2. Brain handoff to laptop: when Brain leaves "working", the companion puts
//      the phone down (`phone_putdown`) and returns to the laptop steady state.
//   3. Session switch + laptop swap & rapid-switch dizzy: `session:switch` plays a
//      random variant from LAPTOP_SWAP_VARIANTS (`laptop_swap` right-turn crouch 2.00s,
//      `laptop_swap_1` center squat 1.80s, `laptop_swap_2` left-turn 2.14s) and
//      calls `ctx.swapLaptop()` on its `swap_laptop` clip:mark, with a per-variant
//      safety fallback commit if preempted or if a mark is dropped.
//      4+ session switches within 4.5s commit immediately and play `dizzy` ->
//      `dizzy_shake` -> `dizzy_recover` before settling. When Brain holds the phone or
//      the companion is asleep/holding the phone, commits `ctx.swapLaptop()` silently
//      without interrupting the body pose.
//   4. Metadata-unambiguous deterministic clips only: no auto-triggered semantic
//      emotion clips (`clap_cheer`, etc. remain archived for future Body Agent use).
//
// Pure ES module (no imports, no DOM/network/THREE access, fast & synchronous).

const ERROR_STREAK_WINDOW_MS = 15000;
const SESSION_DIZZY_WINDOW_MS = 4500;
const SESSION_DIZZY_THRESHOLD = 4;
const SESSION_DIZZY_COOLDOWN_MS = 6000;
const SESSION_DIZZY_MAX_EXTEND_MS = 2400;
const SWAP_FALLBACK_MS = 800;
const DEFAULT_CROSSFADE_MS = 240;
const TICK_MS = 50;

// Additive reaction clips (blend:"add") play as v3 overlays over the laptop base
// posture so hands never drop off the laptop during nods, shakes, or startles.
const ADDITIVE_CLIPS = new Set(["head_nod", "head_shake", "knock_startle"]);

// Authoritative one-shot clip durations (ms) matching clips-v2/*.clip2.json.
const DUR = {
  laptop_swap: 2000,
  laptop_swap_1: 1800,
  laptop_swap_2: 2140,
  dizzy_hold: 3200,
  dizzy_shake: 360,
  dizzy_recover: 390,
  phone_hold: 1640,
  phone_putdown: 1380,
  phone_facedown_merong: 2450,
  phone_glance: 3040,
  clap_attention: 2050,
  head_nod: 1380,
  head_shake: 1560,
  annoyed_tap: 1850,
  knock_startle: 1650,
  coffee_sip: 7200,
  wakeup_jolt: 2150,
  sleepy_startle: 4800,
};

// Laptop swap variants picked at random on session:switch (avoiding an immediate
// repeat when more than one exists). markMs is the authored `swap_laptop` mark time;
// the fallback commit fires a little after it if the mark event is dropped.
const LAPTOP_SWAP_VARIANTS = [
  { clip: "laptop_swap", ms: DUR.laptop_swap, markMs: 800 },
  { clip: "laptop_swap_1", ms: DUR.laptop_swap_1, markMs: 640 },
  { clip: "laptop_swap_2", ms: DUR.laptop_swap_2, markMs: 880 },
];
const LAPTOP_SWAP_CLIPS = new Set(["laptop_swap", ...LAPTOP_SWAP_VARIANTS.map((v) => v.clip)]);
let lastSwapVariant = null;

function isLaptopSwapClip(clip) {
  return typeof clip === "string" && LAPTOP_SWAP_CLIPS.has(clip);
}

function pickLaptopSwapVariant() {
  const pool = LAPTOP_SWAP_VARIANTS.length > 1
    ? LAPTOP_SWAP_VARIANTS.filter((v) => v.clip !== lastSwapVariant)
    : LAPTOP_SWAP_VARIANTS;
  const pick = pool[Math.floor(Math.random() * pool.length)] ?? LAPTOP_SWAP_VARIANTS[0];
  lastSwapVariant = pick.clip;
  return pick;
}

// Persistent module-level runtime state across 20 Hz update() calls.
const state = {
  initialized: false,
  nowMs: 0,
  seqCounter: 0,

  // Authoritative activity phases.
  brainPhase: "idle", // "idle" | "working" | "waiting_subagent" | "bg_job"
  brainReplying: false,
  pendingBrainPhase: false,
  leadPhase: "idle", // "idle" | "thinking" | "tool" | "replying"
  leadWorkStartMs: null,

  // Companion posture flags.
  holdingPhone: false,
  slackingOnPhone: false,
  asleep: false,
  deepAsleep: false,
  voiceActive: false,
  typingActive: false,
  typingSurface: "",
  ctxVoiceActive: null,
  ctxTypingActive: null,

  // Idle progression.
  idleMs: 0,
  idleStage: 0,
  idleBreakFlip: 0,
  idleEpoch: 0,
  idleStageEpoch: 0,

  // Laptop swap synchronization.
  swapPendingCommit: false,
  swapFallbackAtMs: 0,
  lastSwapCommitMs: -10000,

  // Active step queue & emitted state tracking.
  queue: [],
  activePriority: 0,
  stepElapsedMs: 0,
  emittedKey: null,
  ctxLeadPhase: null,
  breakout: null,
  breakoutSeq: 0,
  sleepSpawn: null,
  cueSeq: 0,
  pendingCues: [],
  sleepSpawnSeq: 0,
  nextSleepSpawnMs: 0,
  wasAsleep: false,

  // Counters & rate limiting.
  recentErrors: [],
  recentSessionSwitches: [],
  dizzyExtendedMs: 0,
  cooldowns: new Map(),
  seen: null,
};

function finite(value) {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

function isTimedStep(step) {
  const ms = finite(step?.ms);
  return ms !== undefined && ms > 0;
}

function moved(previous, next) {
  const value = finite(next);
  return previous === undefined || value === undefined ? 0 : Math.sign(value - previous);
}

function nextSeq() {
  state.seqCounter += 1;
  return state.seqCounter;
}

function localHour(ctx) {
  const clockMs = finite(ctx?.ui?.clockMs);
  if (clockMs === undefined) return 12;
  return new Date(clockMs).getHours();
}

function isNight(ctx) {
  const h = localHour(ctx);
  return h >= 22 || h < 6;
}

function onCooldown(id, now, cooldownMs) {
  if (!cooldownMs) return false;
  const last = state.cooldowns.get(id);
  return last !== undefined && now - last < cooldownMs;
}

function markCooldown(id, now) {
  state.cooldowns.set(id, now);
}

function oneShotStep(clip, ms, extra = null) {
  return {
    clip,
    ms,
    loop: false,
    gaze: extra?.gaze,
    expression: extra?.expression,
    crossfadeMs: extra?.crossfadeMs ?? DEFAULT_CROSSFADE_MS,
    seq: nextSeq(),
  };
}

function loopStep(clip, extra = null) {
  return {
    clip,
    ms: null,
    loop: true,
    gaze: extra?.gaze,
    crossfadeMs: extra?.crossfadeMs ?? DEFAULT_CROSSFADE_MS,
    seq: 0,
  };
}

function laptopSteadyStep() {
  if (state.leadPhase === "thinking") return loopStep("laptop_thinking", { crossfadeMs: 300 });
  if (state.leadPhase === "tool" || state.leadPhase === "replying") {
    return loopStep("laptop_work", { crossfadeMs: 260 });
  }
  return loopStep("idle", { crossfadeMs: 280 });
}

function steadyStep() {
  if (state.brainPhase === "working") {
    return loopStep(state.brainReplying ? "phone_typing" : "phone_browse");
  }
  return laptopSteadyStep();
}

function resetIdle() {
  state.idleMs = 0;
  state.idleEpoch += 1;
}

function rememberCounters(ctx, event = null) {
  const payload = event?.payload ?? {};
  state.seen = {
    running: finite(ctx?.lead?.runningSubagents) ?? state.seen?.running ?? 0,
    unread: finite(ctx?.messenger?.unreadCount) ?? state.seen?.unread ?? 0,
    completions: finite(ctx?.rail?.completions) ?? state.seen?.completions ?? 0,
  };
  if (event?.kind === "lead:tool_activity") {
    state.seen.running = finite(payload.runningSubagents) ?? state.seen.running;
  }
  if (event?.kind === "messenger:unread" || event?.kind === "messenger:read") {
    state.seen.unread = finite(payload.unreadCount) ?? state.seen.unread;
  }
  if (event?.kind === "rail:other_session") {
    state.seen.completions = finite(payload.completions) ?? state.seen.completions;
  }
}

function commitSwapIfPending(ctx, now) {
  if (state.swapPendingCommit) {
    state.swapPendingCommit = false;
    state.swapFallbackAtMs = 0;
    state.lastSwapCommitMs = now;
    if (typeof ctx?.swapLaptop === "function") {
      ctx.swapLaptop();
    }
  }
}

function commitSwapImmediately(ctx, now) {
  state.swapPendingCommit = false;
  state.swapFallbackAtMs = 0;
  state.lastSwapCommitMs = now;
  if (typeof ctx?.swapLaptop === "function") {
    ctx.swapLaptop();
  }
}

// Prepend wake-up or busted-slacking transition before a new laptop action.
function prependRecovery(steps, { urgent = false } = {}) {
  const prefix = [];
  const delta = {};
  if (state.slackingOnPhone) {
    delta.slackingOnPhone = false;
    delta.holdingPhone = false;
    if (!urgent) {
      prefix.push(oneShotStep("phone_facedown_merong", DUR.phone_facedown_merong, { gaze: "camera" }));
    }
  } else if (state.holdingPhone && state.brainPhase !== "working") {
    delta.holdingPhone = false;
    if (!urgent) {
      prefix.push(oneShotStep("phone_putdown", DUR.phone_putdown));
    }
  }
  if (state.asleep) {
    const wasDeep = state.deepAsleep;
    delta.asleep = false;
    delta.deepAsleep = false;
    if (!urgent) {
      prefix.push(
        wasDeep
          ? oneShotStep("sleepy_startle", DUR.sleepy_startle, { gaze: "camera" })
          : oneShotStep("wakeup_jolt", DUR.wakeup_jolt, { gaze: "camera" })
      );
    }
  }
  return { steps: prefix.length ? [...prefix, ...steps] : steps, delta };
}

// Try to enqueue a candidate action if its priority beats or equals the active one-shot.
// Steady-state loops carry activePriority 0 so any new action can transition smoothly.
function enqueueCandidate(candidate, now, ctx) {
  if (!candidate) return false;
  const { id, priority, steps, cooldownMs = 0, isLaptopSwap = false, swapFallbackMs = SWAP_FALLBACK_MS } = candidate;
  if (!steps || !steps.length) return false;
  if (candidate.idleEpoch !== undefined && candidate.idleEpoch !== state.idleEpoch) return false;
  if (onCooldown(id, now, cooldownMs)) return false;

  const current = state.queue[0];
  const playingOneShot = isTimedStep(current);
  if (playingOneShot && priority < state.activePriority) {
    return false;
  }

  // If a higher-priority action preempts an in-progress laptop_swap before its mark,
  // commit the pending laptop texture swap immediately so it is never dropped.
  if (!isLaptopSwap && isLaptopSwapClip(current?.clip) && state.swapPendingCommit) {
    commitSwapIfPending(ctx, now);
  }

  markCooldown(id, now);
  // Activity resets the timer immediately; the corresponding stage reset commits
  // with an accepted body action. Rejected idle stages remain eligible next tick.
  const delta = { ...(state.idleStageEpoch !== state.idleEpoch ? { idleStage: 0 } : {}), ...candidate.delta };
  Object.assign(state, delta);
  state.idleStageEpoch = state.idleEpoch;
  const phone = delta.holdingPhone;
  if (candidate.brainPhase !== undefined ||
      (phone !== undefined && phone === (state.brainPhase === "working") && !state.slackingOnPhone)) {
    state.pendingBrainPhase = false;
  }
  state.queue = steps;
  state.stepElapsedMs = 0;
  state.activePriority = isTimedStep(steps[0]) ? priority : 0;

  if (isLaptopSwap) {
    state.swapPendingCommit = true;
    state.swapFallbackAtMs = now + swapFallbackMs;
  }
  return true;
}

// Keep the trailing steady-state step in sync when leadPhase changes mid-one-shot
// (for example, lead:state_change arriving right after session:switch).
function updateTrailingSteady() {
  if (state.brainPhase === "working" || state.holdingPhone || state.asleep) return;
  if (state.queue.length < 2) return;
  const last = state.queue[state.queue.length - 1];
  if (last && last.ms === null) {
    state.queue[state.queue.length - 1] = laptopSteadyStep();
  }
}

// ---------------------------------------------------------------------------
// Brain handlers (Priority 55 / 54 — strict top priority)
// ---------------------------------------------------------------------------

function handleBrainPhase(nextPhase, replying, now) {
  const prevPhase = state.brainPhase;
  state.brainPhase = nextPhase;
  state.brainReplying = Boolean(replying);

  if (nextPhase === "working") {
    resetIdle();
    const targetClip = state.brainReplying ? "phone_typing" : "phone_browse";
    const cur = state.queue[0];
    // Preserve an in-progress phone_hold (or wakeup_jolt -> phone_hold) instead of snapping mid-lift.
    if (
      state.holdingPhone &&
      !state.slackingOnPhone &&
      state.queue.length >= 2 &&
      (cur?.clip === "phone_hold" ||
        (cur?.clip === "wakeup_jolt" && state.queue[1]?.clip === "phone_hold"))
    ) {
      state.queue[state.queue.length - 1] = loopStep(targetClip);
      state.activePriority = Math.max(state.activePriority, 55);
      state.pendingBrainPhase = false;
      return null;
    }
    const steps = [];
    const delta = { holdingPhone: true, slackingOnPhone: false, asleep: false, deepAsleep: false };
    if (state.asleep) {
      steps.push(oneShotStep("wakeup_jolt", DUR.wakeup_jolt, { gaze: "camera" }));
    }
    if (!state.holdingPhone) {
      steps.push(oneShotStep("phone_hold", DUR.phone_hold));
    }
    steps.push(loopStep(targetClip));
    return {
      id: state.brainReplying ? "brain_phone_typing" : "brain_phone_working",
      priority: 55,
      brainPhase: nextPhase,
      delta,
      steps,
    };
  }

  // Brain left "working" -> waiting_subagent / bg_job / idle: put phone down and return to laptop.
  if (prevPhase === "working" || (state.holdingPhone && !state.slackingOnPhone)) {
    resetIdle();
    return {
      id: `brain_handoff_${nextPhase}`,
      priority: 54,
      brainPhase: nextPhase,
      delta: { holdingPhone: false, slackingOnPhone: false },
      steps: [oneShotStep("phone_putdown", DUR.phone_putdown), laptopSteadyStep()],
    };
  }

  return null;
}

// ---------------------------------------------------------------------------
// Workspace lead, session switch & user handlers
// ---------------------------------------------------------------------------

function handleLeadState(phase) {
  const prev = state.leadPhase;
  state.leadPhase = phase;

  if (phase === "thinking" || phase === "tool" || phase === "replying") {
    if (state.leadWorkStartMs === null) state.leadWorkStartMs = state.nowMs;
    resetIdle();
  }

  // Brain active work always keeps the phone.
  if (state.brainPhase === "working") return null;

  // If a higher-priority one-shot (e.g. laptop_swap) is playing, update its landing step.
  updateTrailingSteady();

  if (phase === "thinking") {
    const recovery = prependRecovery([loopStep("laptop_thinking", { crossfadeMs: 300 })]);
    return { id: "lead_thinking", priority: 30, ...recovery };
  }
  if (phase === "tool" || phase === "replying") {
    const recovery = prependRecovery([loopStep("laptop_work", { crossfadeMs: 260 })]);
    return { id: `lead_${phase}`, priority: 30, ...recovery };
  }
  if (prev === "thinking" || prev === "tool" || prev === "replying") {
    state.leadWorkStartMs = null;
    if (phase === "idle") resetIdle();
    if (!state.holdingPhone && !state.asleep) {
      return { id: "lead_idle_settle", priority: 12, steps: [loopStep("idle", { crossfadeMs: 280 })] };
    }
  } else if (phase === "idle" && prev !== "idle") {
    state.leadWorkStartMs = null;
    resetIdle();
    if (!state.holdingPhone && !state.asleep) {
      return { id: "lead_idle_settle", priority: 12, steps: [loopStep("idle", { crossfadeMs: 280 })] };
    }
  }
  return null;
}

function handleSessionSwitch(payload, now, ctx) {
  if (payload && payload.changed === false && !ctx?.pendingLaptopSwap) {
    return null;
  }

  // Track recent switches in a sliding window for rapid-switch dizziness.
  state.recentSessionSwitches.push(now);
  state.recentSessionSwitches = state.recentSessionSwitches.filter(
    (t) => now - t <= SESSION_DIZZY_WINDOW_MS
  );

  // Never interrupt Brain phone work, phone holding, or sleep — commit laptop swap silently.
  if (state.brainPhase === "working" || state.holdingPhone || state.asleep) {
    commitSwapImmediately(ctx, now);
    return null;
  }

  const current = state.queue[0];

  // Already dizzy: commit laptop swap silently and mildly extend dizzy sway while spammed.
  if (current?.clip === "dizzy") {
    commitSwapImmediately(ctx, now);
    updateTrailingSteady();
    if (state.dizzyExtendedMs < SESSION_DIZZY_MAX_EXTEND_MS) {
      const extend = Math.min(state.stepElapsedMs, 800);
      state.stepElapsedMs -= extend;
      state.dizzyExtendedMs += extend;
    }
    return null;
  }
  if (current?.clip === "dizzy_shake" || current?.clip === "dizzy_recover") {
    commitSwapImmediately(ctx, now);
    updateTrailingSteady();
    return null;
  }

  // Rapid session switching (4+ within 4.5s) -> dizzy -> dizzy_shake -> dizzy_recover!
  if (
    state.recentSessionSwitches.length >= SESSION_DIZZY_THRESHOLD &&
    !onCooldown("session_switch_dizzy", now, SESSION_DIZZY_COOLDOWN_MS) &&
    !(isTimedStep(current) && state.activePriority > 47)
  ) {
    state.recentSessionSwitches = [];
    state.dizzyExtendedMs = 0;
    resetIdle();
    return {
      id: "session_switch_dizzy",
      priority: 47,
      cooldownMs: SESSION_DIZZY_COOLDOWN_MS,
      isLaptopDizzy: true,
      steps: [
        {
          clip: "dizzy",
          ms: DUR.dizzy_hold,
          loop: true,
          crossfadeMs: 220,
          seq: nextSeq(),
        },
        oneShotStep("dizzy_shake", DUR.dizzy_shake, { crossfadeMs: 80 }),
        oneShotStep("dizzy_recover", DUR.dizzy_recover, { crossfadeMs: 60 }),
        laptopSteadyStep(),
      ],
    };
  }

  // If laptop_swap is already descending toward its swap_laptop mark, let it commit on mark.
  if (isLaptopSwapClip(current?.clip) && state.swapPendingCommit) {
    updateTrailingSteady();
    return null;
  }

  // Debounce rapid rail clicks: commit laptop texture silently if within cooldown.
  if (onCooldown("session_switch_swap", now, 500)) {
    commitSwapImmediately(ctx, now);
    return null;
  }

  // If an urgent higher-priority one-shot (>46) is running, commit silently rather than clobbering it.
  if (isTimedStep(current) && state.activePriority > 46) {
    commitSwapImmediately(ctx, now);
    return null;
  }

  resetIdle();

  const variant = pickLaptopSwapVariant();
  return {
    id: "session_switch_swap",
    priority: 46,
    cooldownMs: 500,
    isLaptopSwap: true,
    swapFallbackMs: variant.markMs + 360,
    steps: [
      oneShotStep(variant.clip, variant.ms, { crossfadeMs: 80 }),
      laptopSteadyStep(),
    ],
  };
}

function handlePermissionWait() {
  resetIdle();
  if (state.brainPhase === "working") return null;
  const recovery = prependRecovery(
    [
      oneShotStep("clap_attention", DUR.clap_attention, { gaze: "camera", expression: "focused" }),
      laptopSteadyStep(),
    ],
    { urgent: true }
  );
  return { id: "attention_approval", priority: 52, cooldownMs: 1200, ...recovery };
}

function handleLeadError(now) {
  resetIdle();
  state.recentErrors.push(now);
  state.recentErrors = state.recentErrors.filter((t) => now - t <= ERROR_STREAK_WINDOW_MS);
  if (state.brainPhase === "working") return null;

  const repeated = state.recentErrors.length >= 2;
  const body = repeated
    ? [
        oneShotStep("annoyed_tap", DUR.annoyed_tap, { gaze: "camera", expression: "cry" }),
        oneShotStep("head_shake", DUR.head_shake, { gaze: "camera", expression: "cry" }),
        laptopSteadyStep(),
      ]
    : [
        oneShotStep("head_shake", DUR.head_shake, { gaze: "down", expression: "cry" }),
        laptopSteadyStep(),
      ];

  const recovery = prependRecovery(body, { urgent: true });
  return {
    id: repeated ? "lead_error_streak" : "lead_error",
    priority: 50,
    cooldownMs: 1500,
    ...recovery,
  };
}

function handleTurnDone() {
  state.leadWorkStartMs = null;
  state.leadPhase = "idle";
  resetIdle();
  if (state.brainPhase === "working") return null;

  updateTrailingSteady();

  const reaction = oneShotStep("head_nod", DUR.head_nod, { gaze: "camera" });
  const recovery = prependRecovery([reaction, loopStep("idle", { crossfadeMs: 280 })]);
  return { id: "turn_done_nod", priority: 48, cooldownMs: 1200, ...recovery };
}

function handleSubagentDelta(delta) {
  if (state.brainPhase === "working") return null;
  if (delta === 0) return null;
  resetIdle();
  const recovery = prependRecovery([
    oneShotStep("head_nod", DUR.head_nod, { gaze: "camera" }),
    laptopSteadyStep(),
  ]);
  return {
    id: delta > 0 ? "subagent_spawn_nod" : "subagent_return_nod",
    priority: 44,
    cooldownMs: 800,
    ...recovery,
  };
}

function handleUnreadMail() {
  if (state.brainPhase === "working") return null;
  if (state.leadPhase !== "idle") return null;
  // Do not wake from sleep or slam down a phone already in hand for a background unread tick.
  if (state.asleep || state.holdingPhone) return null;
  resetIdle();
  return {
    id: "mail_phone_glance",
    priority: 42,
    cooldownMs: 4000,
    steps: [oneShotStep("phone_glance", DUR.phone_glance), loopStep("idle", { crossfadeMs: 280 })],
  };
}

function handleOtherSessionDone() {
  if (state.brainPhase === "working") return null;
  if (state.leadPhase !== "idle") return null;
  // Do not wake from sleep or bust phone slacking for another background session completing.
  if (state.asleep || state.holdingPhone) return null;
  resetIdle();
  return {
    id: "other_session_nod",
    priority: 42,
    cooldownMs: 3000,
    steps: [
      oneShotStep("head_nod", DUR.head_nod, { gaze: "rail-alert" }),
      loopStep("idle", { crossfadeMs: 280 }),
    ],
  };
}

function handleVoiceActivity(payload) {
  const active = Boolean(payload?.active);
  const wasActive = state.voiceActive;
  state.voiceActive = active;
  resetIdle();

  if (state.brainPhase === "working") return null;

  if (active) {
    const recovery = prependRecovery([loopStep("idle", { gaze: "camera", crossfadeMs: 260 })]);
    return { id: "user_voice_listen", priority: 38, ...recovery };
  }
  if (wasActive && !active) {
    return {
      id: "user_voice_ack",
      priority: 38,
      cooldownMs: 600,
      steps: [oneShotStep("head_nod", DUR.head_nod, { gaze: "camera" }), laptopSteadyStep()],
    };
  }
  return null;
}

function handleTypingActivity(payload) {
  const active = Boolean(payload?.active);
  const surface = String(payload?.surface ?? "");
  state.typingActive = active;
  state.typingSurface = active ? surface : "";
  resetIdle();

  if (state.brainPhase === "working") return null;
  if (!active) {
    // Release the phone when messenger typing ends so holdingPhone never sticks.
    if (state.holdingPhone && !state.slackingOnPhone) {
      return {
        id: "user_typing_messenger_end",
        priority: 36,
        delta: { holdingPhone: false },
        steps: [oneShotStep("phone_putdown", DUR.phone_putdown), laptopSteadyStep()],
      };
    }
    return null;
  }

  if (surface === "companion-messenger") {
    if (
      state.holdingPhone &&
      !state.slackingOnPhone &&
      !state.asleep &&
      state.queue[0]?.clip === "phone_browse"
    ) {
      return null;
    }
    const steps = [];
    const delta = { holdingPhone: true, slackingOnPhone: false, asleep: false, deepAsleep: false };
    if (state.asleep) {
      steps.push(oneShotStep("wakeup_jolt", DUR.wakeup_jolt, { gaze: "camera" }));
    }
    if (!state.holdingPhone) {
      steps.push(oneShotStep("phone_hold", DUR.phone_hold));
    }
    steps.push(loopStep("phone_browse"));
    return { id: "user_typing_messenger", priority: 36, cooldownMs: 1500, steps, delta };
  }

  // Main composer / whiteboard: wake up or bust slacking, then watch attentively.
  if (state.slackingOnPhone || state.asleep || state.holdingPhone) {
    const recovery = prependRecovery([loopStep("idle", { gaze: "cursor", crossfadeMs: 260 })]);
    return { id: "user_typing_attention", priority: 36, cooldownMs: 1500, ...recovery };
  }
  return null;
}

function handlePointer(payload) {
  if (payload?.action === "hover") return null;
  resetIdle();
  if (payload?.action === "poke" && payload.knock) {
    // Optional coordinates are also the feature probe for directional-gaze hosts.
    const gaze = Number.isFinite(payload.knock.dirX) && Number.isFinite(payload.knock.dirY)
      ? { target: "dir", x: payload.knock.dirX, y: payload.knock.dirY } : "camera";
    const rawKind = typeof payload.knock.kind === "string" ? payload.knock.kind : "";
    const rawDur = finite(DUR[rawKind]);
    const kind = rawDur !== undefined && rawDur > 0 ? rawKind : "knock_startle";
    const ms = rawDur !== undefined && rawDur > 0 ? rawDur : DUR.knock_startle;
    const delta = {
      asleep: false,
      deepAsleep: false,
      idleStage: 0,
      ...(state.brainPhase !== "working" ? { holdingPhone: false, slackingOnPhone: false } : {}),
    };
    return {
      id: "classified_poke",
      priority: 100,
      steps: [
        oneShotStep(kind, ms, { gaze }),
        steadyStep(),
      ],
      delta,
    };
  }
  if (state.brainPhase === "working") return null;

  if (payload?.action === "poke") {
    const recovery = prependRecovery(
      [oneShotStep("knock_startle", DUR.knock_startle, { gaze: "camera" }), laptopSteadyStep()],
      { urgent: true }
    );
    return { id: "user_poke_startle", priority: 40, cooldownMs: 2500, ...recovery };
  }

  if (!state.slackingOnPhone && !state.asleep) return null;
  return {
    id: "user_returned_wake",
    priority: 34,
    cooldownMs: 1500,
    ...prependRecovery([laptopSteadyStep()]),
  };
}

function handleUserPresence() {
  resetIdle();
  if (state.brainPhase === "working") return null;
  if (!state.slackingOnPhone && !state.asleep) return null;
  return {
    id: "user_returned_wake",
    priority: 34,
    cooldownMs: 1500,
    ...prependRecovery([laptopSteadyStep()]),
  };
}

// ---------------------------------------------------------------------------
// Idle & circadian routine (driven by ui:idle and dtMs ticks)
// ---------------------------------------------------------------------------

function advanceIdleRoutine(ctx) {
  if (state.brainPhase === "working") return null;
  if (state.leadPhase !== "idle") return null;
  if (state.voiceActive || state.typingActive) return null;

  const night = isNight(ctx);
  const tRelax = 35000;
  const tBreak = 75000;
  const tSlack = 130000;
  const tSleepy = night ? 90000 : 210000;
  const tDeep = night ? 150000 : 300000;
  const stage = state.idleStageEpoch === state.idleEpoch ? state.idleStage : 0;
  const idleEpoch = state.idleEpoch;

  if (state.idleMs >= tDeep && stage < 5) {
    const delta = { idleStage: 5, asleep: true, deepAsleep: true, holdingPhone: false, slackingOnPhone: false };
    const steps = [];
    if (state.holdingPhone) {
      steps.push(oneShotStep("phone_putdown", DUR.phone_putdown));
    }
    steps.push(loopStep("sleepy_deep", { crossfadeMs: 420 }));
    return { id: "idle_sleepy_deep", priority: 16, cooldownMs: 5000, steps, delta, idleEpoch };
  }

  if (state.idleMs >= tSleepy && stage < 4) {
    const delta = { idleStage: 4, asleep: true, deepAsleep: false, holdingPhone: false, slackingOnPhone: false };
    const steps = [];
    if (state.holdingPhone) {
      steps.push(oneShotStep("phone_putdown", DUR.phone_putdown));
    }
    steps.push(loopStep("sleepy", { crossfadeMs: 420 }));
    return { id: "idle_sleepy", priority: 15, cooldownMs: 5000, steps, delta, idleEpoch };
  }

  if (!night && state.idleMs >= tSlack && stage < 3) {
    return {
      id: "idle_phone_slack",
      priority: 14,
      cooldownMs: 8000,
      delta: { idleStage: 3, holdingPhone: true, slackingOnPhone: true },
      idleEpoch,
      steps: [oneShotStep("phone_hold", DUR.phone_hold), loopStep("phone_browse")],
    };
  }

  if (state.idleMs >= tBreak && stage < 2) {
    const takeCoffee = !night && state.idleBreakFlip % 2 === 0;
    const delta = {
      idleStage: 2,
      idleBreakFlip: state.idleBreakFlip + 1,
      holdingPhone: false,
      slackingOnPhone: false,
    };
    const prefix = state.holdingPhone ? [oneShotStep("phone_putdown", DUR.phone_putdown)] : [];
    if (takeCoffee) {
      return {
        id: "idle_coffee_sip",
        priority: 13,
        cooldownMs: 15000,
        delta,
        idleEpoch,
        steps: [...prefix, oneShotStep("coffee_sip", DUR.coffee_sip), loopStep("idle_relaxed", { crossfadeMs: 360 })],
      };
    }
    return {
      id: "idle_phone_glance",
      priority: 13,
      cooldownMs: 10000,
      delta,
      idleEpoch,
      steps: [...prefix, oneShotStep("phone_glance", DUR.phone_glance), loopStep("idle_relaxed", { crossfadeMs: 360 })],
    };
  }

  if (state.idleMs >= tRelax && stage < 1) {
    const steps = [];
    if (state.holdingPhone) {
      steps.push(oneShotStep("phone_putdown", DUR.phone_putdown));
    }
    steps.push(loopStep("idle_relaxed", { crossfadeMs: 420 }));
    return {
      id: "idle_relaxed_enter",
      priority: 10,
      cooldownMs: 5000,
      delta: { idleStage: 1, holdingPhone: false, slackingOnPhone: false },
      idleEpoch,
      steps,
    };
  }

  return null;
}

// ---------------------------------------------------------------------------
// MixerState emission
// ---------------------------------------------------------------------------

function declareRailAlert() {
  state.breakout = { mode: "bleed", target: "rail-alert", reason: "rail-alert",
    durationMs: 2600, seq: ++state.breakoutSeq };
}

function queueCue(assetId, ctx) {
  if (ctx?.notifications?.autoCues === false || ctx?.notifications?.disabled?.includes(assetId)) return;
  state.pendingCues.push({ id: "cue_" + assetId, kind: "particle", assetId,
    anchor: "laptop#top", ttlMs: 1200, seq: ++state.cueSeq });
}

function cueSpawns() {
  const spawns = state.pendingCues.splice(0, state.sleepSpawn ? 15 : 16);
  if (state.sleepSpawn) {
    spawns.unshift(state.sleepSpawn);
    state.sleepSpawn = null;
  }
  return spawns;
}

function buildMixerState() {
  const cur = state.queue[0];
  if (!cur) return null;
  const expression = state.asleep
    ? "idle_doze"
    : cur.expression
      ? cur.expression
      : state.leadPhase === "error"
        ? "cry"
        : ["replying", "tool", "permission"].includes(state.leadPhase)
          ? "focused"
          : "";
  if (state.asleep && (!state.wasAsleep || state.nowMs >= state.nextSleepSpawnMs)) {
    state.sleepSpawn = { id: "sleep_zzz", kind: "particle", assetId: "zzz", ttlMs: 2400,
      seq: ++state.sleepSpawnSeq };
    state.nextSleepSpawnMs = state.nowMs + 3000;
  } else if (!state.asleep && state.wasAsleep) {
    state.sleepSpawn = { id: "sleep_zzz", action: "despawn", seq: ++state.sleepSpawnSeq };
  }
  state.wasAsleep = state.asleep;
  const faceKey = `${expression}|${state.asleep}|${state.sleepSpawnSeq}|${state.breakoutSeq}|${state.cueSeq}`;
  const gazeKey = cur.gaze?.target === "dir"
    ? `dir:${cur.gaze.x},${cur.gaze.y}${cur.gaze.weight === undefined ? "" : "," + cur.gaze.weight}`
    : cur.gaze ?? "";

  if (ADDITIVE_CLIPS.has(cur.clip)) {
    const steady = steadyStep();
    const key = `${steady.clip}|1|0|ov:${cur.clip}:${cur.seq}|${gazeKey}|${faceKey}`;
    if (key === state.emittedKey && !state.pendingCues.length && !state.sleepSpawn && !state.breakout) {
      return null;
    }
    state.emittedKey = key;

    const out = {
      base: {
        clip: steady.clip,
        loop: true,
        crossfadeMs: steady.crossfadeMs ?? DEFAULT_CROSSFADE_MS,
        ease: "inOut",
      },
      overlays: [
        {
          id: "reaction",
          clip: cur.clip,
          loop: false,
          fadeInMs: 140,
          fadeOutMs: 240,
          ease: "inOut",
          seq: cur.seq,
        },
      ],
      nextTickMs: TICK_MS,
    };
    if (cur.gaze) out.gaze = cur.gaze;
    if (expression) out.expression = expression;
    if (state.asleep) out.reflex = { blink: "off" };
    if (state.sleepSpawn || state.pendingCues.length) out.spawns = cueSpawns();
    if (state.breakout) {
      out.breakout = state.breakout;
      state.breakout = null;
    }
    return out;
  }

  const key = `${cur.clip}|${cur.loop ? 1 : 0}|${cur.seq}|${gazeKey}|${faceKey}`;
  if (key === state.emittedKey && !state.pendingCues.length && !state.sleepSpawn && !state.breakout) {
    return null;
  }
  state.emittedKey = key;

  const base = {
    clip: cur.clip,
    loop: Boolean(cur.loop),
    crossfadeMs: cur.crossfadeMs ?? DEFAULT_CROSSFADE_MS,
    ease: "inOut",
  };
  if (cur.seq > 0) base.seq = cur.seq;

  const out = {
    base,
    overlays: [],
    nextTickMs: TICK_MS,
  };
  if (cur.gaze) out.gaze = cur.gaze;
  if (expression) out.expression = expression;
  if (state.asleep) out.reflex = { blink: "off" };
  if (state.sleepSpawn || state.pendingCues.length) out.spawns = cueSpawns();
  if (state.breakout) {
    out.breakout = state.breakout;
    state.breakout = null;
  }
  return out;
}

function advanceQueue(dt, now, ctx) {
  if (!state.queue.length) return;
  let cur = state.queue[0];
  if (cur.ms === null) return;

  // Guard against any non-finite or non-positive timed step so the queue can never freeze.
  if (!isTimedStep(cur)) {
    if (isLaptopSwapClip(cur.clip) && state.swapPendingCommit) {
      commitSwapIfPending(ctx, now);
    }
    state.queue.shift();
    if (!state.queue.length) {
      state.queue = [steadyStep()];
    }
    if (!isTimedStep(state.queue[0])) state.activePriority = 0;
    state.stepElapsedMs = 0;
    return;
  }

  state.stepElapsedMs += dt;
  while (state.queue.length > 1 && cur.ms !== null && (!isTimedStep(cur) || state.stepElapsedMs >= cur.ms)) {
    if (isTimedStep(cur)) state.stepElapsedMs -= cur.ms;
    if (isLaptopSwapClip(cur.clip) && state.swapPendingCommit) {
      commitSwapIfPending(ctx, now);
    }
    state.queue.shift();
    cur = state.queue[0];
    if (cur.ms === null) {
      state.activePriority = 0;
      state.stepElapsedMs = 0;
      break;
    }
  }

  // If a timed step was the only queue entry and finished, settle cleanly.
  if (state.queue.length === 1 && cur.ms !== null && (!isTimedStep(cur) || state.stepElapsedMs >= cur.ms)) {
    if (isLaptopSwapClip(cur.clip) && state.swapPendingCommit) {
      commitSwapIfPending(ctx, now);
    }
    state.queue = [steadyStep()];
    state.activePriority = 0;
    state.stepElapsedMs = 0;
  }

  // Safety fallback: commit laptop swap if clip:mark was missed or delayed.
  if (state.swapPendingCommit && now >= state.swapFallbackAtMs) {
    commitSwapIfPending(ctx, now);
  }
}

// ---------------------------------------------------------------------------
// Export: v3 update(dtMs, events, ctx)
// ---------------------------------------------------------------------------

export function update(dtMs, events, ctx) {
  const dt = Math.max(0, finite(dtMs) ?? 0);
  const clockNow = finite(ctx?.ui?.clockMs);
  const now = clockNow !== undefined ? clockNow : state.nowMs + dt;
  state.nowMs = now;

  // Cold-start initialization from ctx.
  if (!state.initialized) {
    state.initialized = true;
    state.brainPhase = String(ctx?.brain?.phase ?? "idle");
    state.brainReplying = Boolean(ctx?.brain?.replying);
    state.leadPhase = String(ctx?.lead?.phase ?? "idle");
    state.ctxLeadPhase = state.leadPhase;
    state.ctxVoiceActive = typeof ctx?.input?.voice?.active === "boolean" ? ctx.input.voice.active : null;
    state.ctxTypingActive = typeof ctx?.input?.typing?.active === "boolean" ? ctx.input.typing.active : null;
    if (state.leadPhase === "thinking" || state.leadPhase === "tool" || state.leadPhase === "replying") {
      state.leadWorkStartMs = now;
    }
    rememberCounters(ctx);

    if (state.brainPhase === "working") {
      enqueueCandidate({ id: "initial_phone", priority: 0, delta: { holdingPhone: true },
        steps: [steadyStep()] }, now, ctx);
    } else {
      state.queue = [laptopSteadyStep()];
    }
    state.activePriority = 0;
    state.stepElapsedMs = 0;

    // Commit any stale pendingLaptopSwap silently on cold start (no bow on initial load).
    if (ctx?.pendingLaptopSwap) {
      commitSwapImmediately(ctx, now);
    }
  } else {
    advanceQueue(dt, now, ctx);
  }

  const batch = Array.isArray(events) ? [...events] : [];
  const ctxPhase = String(ctx?.lead?.phase ?? "idle");
  if (ctxPhase !== state.ctxLeadPhase) {
    state.ctxLeadPhase = ctxPhase;
    const hasMatchingLeadChange = batch.some(
      (ev) => ev?.kind === "lead:state_change" && String(ev.payload?.phase ?? ctxPhase) === ctxPhase
    );
    if (!hasMatchingLeadChange) {
      batch.unshift({ kind: "lead:state_change", payload: { phase: ctxPhase } });
    }
  }
  if (typeof ctx?.input?.voice?.active === "boolean") {
    const nextCtxVoice = ctx.input.voice.active;
    if (state.ctxVoiceActive !== null && nextCtxVoice !== state.ctxVoiceActive) {
      if (!batch.some((ev) => ev?.kind === "user:voice_activity")) {
        batch.push({
          kind: "user:voice_activity",
          payload: { active: nextCtxVoice, stage: ctx.input.voice.stage, surface: ctx.input.voice.surface },
        });
      }
    }
    state.ctxVoiceActive = nextCtxVoice;
  }
  if (typeof ctx?.input?.typing?.active === "boolean") {
    const nextCtxTyping = ctx.input.typing.active;
    if (state.ctxTypingActive !== null && nextCtxTyping !== state.ctxTypingActive) {
      if (!batch.some((ev) => ev?.kind === "user:typing_activity")) {
        batch.push({
          kind: "user:typing_activity",
          payload: { active: nextCtxTyping, surface: ctx.input.typing.surface },
        });
      }
    }
    state.ctxTypingActive = nextCtxTyping;
  }

  // Process clip:mark first so swap_laptop commits immediately on its authored beat.
  let sawBrainEvent = false;
  let triedBrainPhase = false;
  let sawSessionSwitch = false;
  let bestCandidate = null;
  const candidates = [];

  const consider = (cand) => {
    if (!cand) return;
    candidates.push(cand);
  };
  const considerBrainPhase = (phase, replying) => {
    triedBrainPhase = true;
    const cand = handleBrainPhase(phase, replying, now);
    // Keep the phase obligation even if another candidate wins this batch.
    state.pendingBrainPhase = Boolean(cand);
    consider(cand);
  };

  for (let i = 0; i < batch.length; i += 1) {
    const ev = batch[i];
    if (!ev || typeof ev.kind !== "string") continue;
    const payload = ev.payload ?? {};

    switch (ev.kind) {
      case "clip:mark": {
        if (isLaptopSwapClip(payload.clip) && payload.mark === "swap_laptop") {
          commitSwapIfPending(ctx, now);
        }
        break;
      }
      case "brain:phase": {
        sawBrainEvent = true;
        const nextPhase = String(payload.next ?? payload.phase ?? ctx?.brain?.phase ?? "idle");
        const replying = Boolean(payload.replying ?? payload.subphase === "replying");
        considerBrainPhase(nextPhase, replying);
        break;
      }
      case "brain:state": {
        // Informational only; phase edges and the context snapshot own activity.
        break;
      }
      case "lead:state_change": {
        const phase = String(payload.phase ?? ctx?.lead?.phase ?? "idle");
        consider(handleLeadState(phase));
        break;
      }
      case "session:switch": {
        if (payload.changed !== false || ctx?.pendingLaptopSwap) {
          sawSessionSwitch = true;
        }
        consider(handleSessionSwitch(payload, now, ctx));
        break;
      }
      case "lead:permission_wait": {
        declareRailAlert();
        consider(handlePermissionWait());
        break;
      }
      case "alert:fired": {
        if (payload.urgency === "alarm") {
          declareRailAlert();
          consider(handlePermissionWait());
        }
        break;
      }
      case "lead:error": {
        declareRailAlert();
        consider(handleLeadError(now));
        break;
      }
      case "lead:turn_done": {
        consider(handleTurnDone());
        break;
      }
      case "lead:tool_activity": {
        const nextRunning = finite(payload.runningSubagents);
        const delta = moved(state.seen?.running, nextRunning);
        if (nextRunning !== undefined && state.seen) state.seen.running = nextRunning;
        if (delta) queueCue(delta > 0 ? "agent_spawn" : "agent_done", ctx);
        consider(handleSubagentDelta(delta));
        break;
      }
      case "mail:received": { queueCue("mail_new", ctx); break; }
      case "mail:sent": { queueCue("mail_sent", ctx); break; }
      case "messenger:unread": {
        const nextUnread = finite(payload.unreadCount);
        if (moved(state.seen?.unread, nextUnread) > 0) {
          consider(handleUnreadMail());
        }
        if (nextUnread !== undefined && state.seen) state.seen.unread = nextUnread;
        break;
      }
      case "messenger:read": {
        const nextUnread = finite(payload.unreadCount);
        if (nextUnread !== undefined && state.seen) state.seen.unread = nextUnread;
        break;
      }
      case "messenger:close": {
        if (state.typingSurface === "companion-messenger") {
          state.typingActive = false;
          state.typingSurface = "";
        }
        if (state.brainPhase !== "working" && state.holdingPhone && !state.slackingOnPhone) {
          consider({
            id: "messenger_close_putdown",
            priority: 36,
            delta: { holdingPhone: false },
            steps: [oneShotStep("phone_putdown", DUR.phone_putdown), laptopSteadyStep()],
          });
        }
        break;
      }
      case "rail:other_session": {
        const nextCompletions = finite(payload.completions);
        if (moved(state.seen?.completions, nextCompletions) > 0) {
          consider(handleOtherSessionDone());
        }
        if (nextCompletions !== undefined && state.seen) state.seen.completions = nextCompletions;
        break;
      }
      case "user:voice_activity": {
        consider(handleVoiceActivity(payload));
        break;
      }
      case "user:typing_activity": {
        consider(handleTypingActivity(payload));
        break;
      }
      case "user:message_send": {
        consider(handleUserPresence());
        break;
      }
      case "ui:idle": {
        if (
          state.brainPhase !== "working" &&
          state.leadPhase === "idle" &&
          !state.voiceActive &&
          !state.typingActive
        ) {
          const reportedIdle = finite(payload.idleMs);
          if (reportedIdle !== undefined) {
            state.idleMs = Math.max(state.idleMs, reportedIdle);
          }
          consider(advanceIdleRoutine(ctx));
        }
        break;
      }
      case "ui:pointer": {
        consider(handlePointer(payload));
        break;
      }
      case "ui:scroll": {
        if (!state.asleep && !state.slackingOnPhone) resetIdle();
        break;
      }
      default:
        break;
    }
  }

  // Sync Brain phase from ctx if it changed without a brain:phase event.
  if (!sawBrainEvent && ctx?.brain?.phase) {
    const ctxBrainPhase = String(ctx.brain.phase);
    const ctxBrainReplying = Boolean(ctx.brain.replying);
    if (
      ctxBrainPhase !== state.brainPhase ||
      (ctxBrainPhase === "working" && ctxBrainReplying !== state.brainReplying)
    ) {
      considerBrainPhase(ctxBrainPhase, ctxBrainReplying);
    }
  }
  if (state.pendingBrainPhase && !triedBrainPhase) {
    considerBrainPhase(state.brainPhase, state.brainReplying);
  }

  // Sync pendingLaptopSwap flag if set on ctx without a session:switch event in this batch.
  if (
    !sawSessionSwitch &&
    ctx?.pendingLaptopSwap &&
    !state.swapPendingCommit &&
    now - state.lastSwapCommitMs >= 200
  ) {
    consider(handleSessionSwitch({ changed: true }, now, ctx));
  }

  for (const cand of candidates) {
    // A newer phase edge or explicit activity can invalidate an earlier proposal.
    if (cand.brainPhase !== undefined && cand.brainPhase !== state.brainPhase) continue;
    if (cand.idleEpoch !== undefined && cand.idleEpoch !== state.idleEpoch) continue;
    if (!bestCandidate || cand.priority >= bestCandidate.priority) bestCandidate = cand;
  }

  if (bestCandidate?.id === "classified_poke") {
    // Preserve every tap delivered together rather than letting batch arbitration drop one.
    const knocks = candidates.filter(cand => cand.id === "classified_poke");
    bestCandidate.steps = [...knocks.map(cand => cand.steps[0]), steadyStep()];
  }
  if (bestCandidate) {
    const accepted = enqueueCandidate(bestCandidate, now, ctx);
    // Choose a laptop landing from the latest lead facts and committed posture.
    if (accepted && (bestCandidate.isLaptopSwap || bestCandidate.isLaptopDizzy ||
        bestCandidate.brainPhase !== undefined)) updateTrailingSteady();
    // If session:switch triggered dizzy or was rejected/beaten by a higher-priority event,
    // commit the laptop texture swap immediately so it never stalls.
    if (
      sawSessionSwitch &&
      (!bestCandidate.isLaptopSwap || !accepted) &&
      !state.swapPendingCommit &&
      state.lastSwapCommitMs !== now
    ) {
      commitSwapImmediately(ctx, now);
    }
  } else if (sawSessionSwitch && !state.swapPendingCommit) {
    // No candidate produced (already handled inside handleSessionSwitch or skipped).
  }

  // Idle routine tick progression when idle at desk.
  if (
    state.brainPhase !== "working" &&
    state.leadPhase === "idle" &&
    !state.voiceActive &&
    !state.typingActive
  ) {
    state.idleMs += dt;
    const idleCand = advanceIdleRoutine(ctx);
    if (idleCand) enqueueCandidate(idleCand, now, ctx);
  }

  rememberCounters(ctx, null);

  // Safety: if a pending laptop swap exists while not playing laptop_swap, commit immediately.
  if (
    ctx?.pendingLaptopSwap &&
    !state.swapPendingCommit &&
    !isLaptopSwapClip(state.queue[0]?.clip) &&
    now - state.lastSwapCommitMs >= 200
  ) {
    commitSwapImmediately(ctx, now);
  }

  // Ensure steady loop matches leadPhase if queue somehow became empty.
  if (!state.queue.length) {
    state.queue = [steadyStep()];
  }

  // Suppress redundant re-emits when steady state did not change.
  return buildMixerState();
}
