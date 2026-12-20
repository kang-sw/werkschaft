// AvatarSample_M2 desk companion state machine (v3 Single Authority).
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
  pillow_rise: 3680,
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
function wakeStep() {
  return state.deepAsleep
    ? oneShotStep("pillow_rise", DUR.pillow_rise, { crossfadeMs: 180 })
    : oneShotStep("wakeup_jolt", DUR.wakeup_jolt, { gaze: "camera" });
}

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
    delta.asleep = false;
    delta.deepAsleep = false;
    if (!urgent) prefix.push(wakeStep());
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
  const waking = current?.clip === "pillow_rise" || current?.clip === "wakeup_jolt";
  const keepWake = waking && !isLaptopSwap && !candidate.isLaptopDizzy &&
    (priority < 50 || candidate.brainPhase !== undefined);
  if (playingOneShot && priority < state.activePriority && !(keepWake && candidate.brainPhase !== undefined)) {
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
  // Finish lifting the arms even when speech or a brief task ends mid-wake.
  // If the pickup hasn't begun, cancel it without miming a phone put-down.
  if (keepWake) {
    const tail = steps[0].clip === "phone_putdown" ? steps.slice(1) : steps;
    state.queue = [current, ...tail];
    state.activePriority = priority;
  } else {
    state.queue = steps;
    state.stepElapsedMs = 0;
    state.activePriority = isTimedStep(steps[0]) ? priority : 0;
  }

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
        (["pillow_rise", "wakeup_jolt"].includes(cur?.clip) && state.queue[1]?.clip === "phone_hold"))
    ) {
      state.queue[state.queue.length - 1] = loopStep(targetClip);
      state.activePriority = Math.max(state.activePriority, 55);
      state.pendingBrainPhase = false;
      return null;
    }
    const steps = [];
    const delta = { holdingPhone: true, slackingOnPhone: false, asleep: false, deepAsleep: false };
    if (state.asleep) {
      steps.push(wakeStep());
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

  // Keep the wake arc intact while a thinking lead switches to tools.
  if (workPhase(phase) && ["pillow_rise", "wakeup_jolt", "phone_facedown_merong"].includes(state.queue[0]?.clip)) return null;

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
  if (active === wasActive) return null;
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
      steps.push(wakeStep());
    }
    if (!state.holdingPhone) {
      steps.push(oneShotStep("phone_hold", DUR.phone_hold));
    }
    steps.push(loopStep("phone_browse"));
    return { id: "user_typing_messenger", priority: 36, cooldownMs: 1500, steps, delta };
  }

  // End optional rest gestures as soon as the composer takes focus.
  if (state.leadPhase === "idle" && GESTURES[state.queue[0]?.clip]) {
    return { id: "typing_refocus", priority: 36, steps: [laptopSteadyStep()] };
  }
  // Main composer / whiteboard: wake up or bust slacking, then watch attentively.
  if (state.slackingOnPhone || state.asleep || state.holdingPhone) {
    const recovery = prependRecovery([loopStep("idle", { gaze: "cursor", crossfadeMs: 260 })]);
    return { id: "user_typing_attention", priority: 36, cooldownMs: 1500, ...recovery };
  }
  return null;
}

function handlePointer(payload) {
  if (!payload?.action || payload.action === "hover") return null;
  resetIdle();
  if (payload?.action === "poke" && (payload.knock || state.deepAsleep)) {
    const knock = payload.knock || {};
    // Optional coordinates are also the feature probe for directional-gaze hosts.
    const gaze = Number.isFinite(knock.dirX) && Number.isFinite(knock.dirY)
      ? { target: "dir", x: knock.dirX, y: knock.dirY } : "camera";
    const rawKind = state.deepAsleep ? "sleepy_startle" : knock.kind;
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

// The desk companion. Only slow traits, quiet timers and stable routines
// can cross a worker lifetime. Never serialize events, identities or commands.
const MEMORY_TTL = 30 * 60 * 1000;
const traits = { fatigue: .16, focus: 0, curiosity: .22, tension: 0, rapport: .08 };
const life = {
  elapsed: 0, next: 0, last: "", previous: "", lastSaved: -15000, changed: false,
  greetingWait: 0, coffeeWait: 0, effectWait: 0, rush: 0,
  beat: null, prompt: null, hiddenAt: null, hovering: false, knockTime: -30000,
  focusChange: null, settle: 0, steamSeq: -1, hoverWait: 0,
};
const ACCENTS = {
  read_closer: 4650, listen_tilt: 3800, look_back: 3340, caught_glance: 2940,
  shoulder_release: 4860, phone_peek: 3750, slow_blink: 3320,
};
const GESTURES = {
  desk_yawn: 5840, eye_rub: 4920, chin_rest: 8360, desk_hello: 3620, desk_stretch: 6620,
};
const unit = x => Math.min(1, Math.max(0, x));
const bounded = (x, max, fallback = 0) => Math.min(max, Math.max(0, finite(x) ?? fallback));
const between = (lo, hi) => Math.round(lo + Math.random() * (hi - lo));
const workPhase = phase => phase === "thinking" || phase === "tool" || phase === "replying";

// One optional host seam. Reading and buffering must be synchronous. The
// module itself is the only memory on legacy hosts; no browser storage.
function characterSlot(ctx, write) {
  try {
    if (!write) return ctx?.memory;
    if (typeof ctx?.setMemory === "function") {
      ctx.setMemory({ schema: 1, value: write(), ttlMs: MEMORY_TTL });
    }
  } catch {
    // An unavailable or full host cache must not disable animation.
  }
}

function restoreCharacter(ctx) {
  if (isNight(ctx)) traits.fatigue = .57;
  life.next = between(15000, 27000);
  const slot = characterSlot(ctx);
  const v = slot?.value;
  // The host stamps the envelope on read. Retain the payload clock for hosts that omit it.
  const saved = finite(slot?.savedAtMs) ?? finite(v?.savedAtMs);
  if (slot?.schema !== 1 || !v || typeof v !== "object" || saved === undefined) return;
  const age = state.nowMs - saved;
  if (age < 0 || age >= MEMORY_TTL) return;

  for (const name of Object.keys(traits)) traits[name] = bounded(v[name], 1, traits[name]);
  traits.tension *= Math.exp(-age / 25000);
  traits.focus *= Math.exp(-age / 60000);
  const known = k => typeof k === "string" && (finite(ACCENTS[k]) || finite(GESTURES[k]));
  life.last = known(v.last) ? v.last : "";
  life.previous = known(v.previous) ? v.previous : "";
  life.next = Math.max(4500, bounded(v.next, 120000, life.next) - age);
  life.greetingWait = Math.max(0, bounded(v.greetingWait, 900000) - age);
  life.coffeeWait = Math.max(0, bounded(v.coffeeWait, 900000) - age);
  state.idleBreakFlip = v.flip === 1 ? 1 : 0;
  if (LAPTOP_SWAP_CLIPS.has(v.swap)) lastSwapVariant = v.swap;

  // Current input and work always win. Restore only a settled resting pose.
  if (state.brainPhase === "working" || state.leadPhase !== "idle" ||
      state.voiceActive || state.typingActive || ctx?.ui?.composerTyping || ctx?.alerts?.urgentActive ||
      ctx?.lead?.openAsks > 0 || ctx?.pendingLaptopSwap) return;
  const stage = [1, 2, 3, 4, 5].includes(v.stage) ? v.stage : 0;
  state.idleMs = bounded(v.idle, 360000);
  state.idleStage = stage;
  if (stage >= 4) {
    state.asleep = true;
    state.deepAsleep = stage === 5;
    state.queue = [loopStep(state.deepAsleep ? "sleepy_deep" : "sleepy")];
  } else if (stage === 3 && v.phone === true) {
    state.holdingPhone = state.slackingOnPhone = true;
    state.queue = [loopStep("phone_browse")];
  } else if (stage) state.queue = [loopStep("idle_relaxed")];
}

function saveCharacter(ctx) {
  if (life.elapsed - life.lastSaved < (life.changed ? 750 : 15000)) return;
  life.lastSaved = life.elapsed;
  life.changed = false;
  characterSlot(ctx, () => {
    const stage = restStage();
    const value = {
      savedAtMs: state.nowMs, last: life.last, previous: life.previous,
      next: Math.round(life.next), greetingWait: Math.round(life.greetingWait),
      coffeeWait: Math.round(life.coffeeWait), swap: lastSwapVariant,
      idle: Math.round(bounded(state.idleMs, 360000)), stage,
      phone: state.slackingOnPhone, flip: state.idleBreakFlip % 2,
    };
    for (const k of Object.keys(traits)) value[k] = Math.round(traits[k] * 10000) / 10000;
    return value;
  });
}

function ageCharacter(dt, ctx) {
  life.elapsed += dt;
  for (const k of ["next", "greetingWait", "coffeeWait", "effectWait", "rush", "settle", "hoverWait"]) {
    life[k] = Math.max(0, life[k] - dt);
  }
  const night = isNight(ctx);
  const busy = workPhase(state.leadPhase) || state.brainPhase === "working";
  const seconds = Math.min(dt, 300000) / 1000;
  const approach = (k, target, tau) => {
    traits[k] += (target - traits[k]) * (1 - Math.exp(-seconds / tau));
  };
  approach("focus", busy ? 1 : 0, busy ? 22 : 16);
  approach("tension", 0, 19);
  approach("curiosity", busy ? .13 : .45, 40);
  approach("rapport", .08, 1100);
  const floor = night ? .47 : .075;
  if (state.asleep) approach("fatigue", floor, state.deepAsleep ? 95 : 230);
  else approach("fatigue", night ? .98 : busy ? .82 : .69,
    life.coffeeWait ? 940 : night ? 185 : busy ? 650 : 370);
}


// Attention has a short lifetime. Routine motion may yield at any time
// to a real event; an expressive follow-up never blocks the authority queue.
function suggest(clip, delay, lifetime, priority = 1, cue = "") {
  if (life.prompt && life.elapsed < life.prompt.until && priority < life.prompt.priority) return;
  life.prompt = { clip, due: life.elapsed + delay, until: life.elapsed + delay + lifetime, priority, cue };
}

function notice(kind, payload) {
  const now = life.elapsed;
  if (kind === "user:message_send" || (kind === "ui:pointer" && payload.action === "click")) {
    life.prompt = life.beat = null;
    life.next = Math.max(life.next, 6300);
  }
  if (kind === "ui:pointer") {
    if (!payload.action || payload.action === "hover") {
      const over = payload.hover === "stage";
      if (over && !life.hovering && !life.hoverWait && !state.asleep && !state.holdingPhone) {
        traits.curiosity = unit(traits.curiosity + .17);
        if (!life.next || traits.curiosity > .51 || traits.rapport > .3) {
          suggest("look_back", 700, 2800, 1, "hover");
          life.hoverWait = 22000;
        }
      }
      life.hovering = over;
      if (!over && life.prompt?.cue === "hover") life.prompt = null;
    } else if (payload.action === "poke") {
      const repeat = now - life.knockTime < 12500 || payload.knock?.count > 1;
      life.knockTime = now;
      traits.rapport = unit(traits.rapport + .09);
      traits.curiosity = unit(traits.curiosity + .26);
      traits.tension = unit(traits.tension + .21);
      life.changed = true;
      if (repeat) suggest("look_back", between(3900, 5400), 4400, 3, "question");
    }
  } else if (kind === "user:voice_activity" && payload.active && !state.voiceActive) {
    traits.rapport = unit(traits.rapport + .045);
    suggest("listen_tilt", 310, 3200, 2);
  } else if (kind === "user:voice_activity" && !payload.active) {
    if (life.prompt?.clip === "listen_tilt") life.prompt = null;
  } else if (kind === "ui:focus_change") {
    presence(payload.focused);
  } else if (kind === "messenger:open") {
    traits.curiosity = unit(traits.curiosity + .19);
    if (!state.asleep) suggest("listen_tilt", 380, 2200);
  } else if (kind === "ui:scroll" && Math.abs(payload.scrollVelocity) > .25) {
    if (!life.next && !life.prompt && traits.focus < .65) suggest("read_closer", 420, 1700);
  } else if (kind === "lead:error" || kind === "lead:permission_wait") {
    traits.tension = unit(traits.tension + .39);
    life.prompt = null;
  } else if (kind === "session:switch" && payload.changed !== false) {
    traits.tension = unit(traits.tension + .09);
    life.changed = true;
  } else if (kind === "lead:turn_done" && traits.focus > .78) {
    suggest("shoulder_release", 2900, 3800, 2);
  }
}

function presence(focused) {
  if (typeof focused !== "boolean" || focused === life.focusChange) return;
  life.focusChange = focused;
  if (!focused) {
    life.hiddenAt = life.elapsed;
    life.prompt = null;
  } else if (life.hiddenAt !== null) {
    const away = life.elapsed - life.hiddenAt;
    life.hiddenAt = null;
    if (away >= 90000 && !life.greetingWait && !state.asleep && !state.holdingPhone) {
      suggest("desk_hello", 730, 4600, 2);
    } else if (away > 18000 && !state.asleep) suggest("look_back", 620, 2600);
  }
}

function afterAction(prev, next) {
  if (prev === next) return;
  life.changed = true;
  life.settle = 3100;
  if (workPhase(state.leadPhase) && !["laptop_thinking", "laptop_work"].includes(prev)) {
    life.next = Math.max(life.next, 12500);
  }
  if (prev === "phone_facedown_merong" || prev === "sleepy_startle") {
    life.rush = 6300;
    suggest("caught_glance", 390, 2900, 2, "sweat");
  } else if (prev === "pillow_rise") {
    life.rush = 7800;
  } else if (prev === "coffee_sip" && next === "idle_relaxed") {
    suggest("shoulder_release", 1650, 2900);
  }
}

function chooseBeat(clip) {
  const { fatigue, focus, tension, curiosity, rapport } = traits;
  const options = [];
  const add = (name, weight) => {
    if (name === life.last || weight <= 0) return;
    options.push([name, name === life.previous ? weight * .28 : weight]);
  };
  if (clip === "phone_browse") {
    if (state.slackingOnPhone) add("phone_peek", 1);
  } else if (clip === "laptop_thinking" || clip === "laptop_work") {
    add("read_closer", 1.1 + focus);
    add("shoulder_release", .24 + tension);
    if (clip === "laptop_thinking") add("chin_rest", 1.8);
    if (fatigue > .42) add("slow_blink", fatigue);
  } else if (clip === "idle" || clip === "idle_relaxed") {
    add("shoulder_release", .4 + focus + tension);
    add("look_back", curiosity + .35 * rapport);
    add("chin_rest", .6 + curiosity);
    add("read_closer", .29);
    add("slow_blink", fatigue * .95);
    if (clip === "idle_relaxed") {
      add("desk_stretch", .45 + .4 * fatigue);
      if (fatigue > .36) add("eye_rub", fatigue);
      if (fatigue > .49) add("desk_yawn", fatigue * 1.8);
    }
  }
  let pick = Math.random() * options.reduce((a, v) => a + v[1], 0);
  for (const [name, weight] of options) if ((pick -= weight) < 0) return name;
  return "";
}

// A beat belongs to one compatible base and cannot mutate its clock/queue.
// Full gestures replace only the visual base. Accents keep the desk IK alive.
function directCharacter(ctx, cur) {
  const t = life.elapsed;
  const clip = cur.clip;
  const phone = clip === "phone_browse" && state.slackingOnPhone;
  const working = workPhase(state.leadPhase);
  const desk = clip === "idle" || clip === "idle_relaxed";
  const ready = !isTimedStep(cur) && state.brainPhase !== "working" && !state.asleep &&
    (!state.holdingPhone || phone) && (phone || desk || clip === "laptop_work" || clip === "laptop_thinking") &&
    (state.leadPhase === "idle" || working) && !ctx?.alerts?.urgentActive &&
    !(ctx?.lead?.openAsks > 0) && !ctx?.pendingLaptopSwap && ctx?.ui?.visible !== false;
  if (life.prompt && (t >= life.prompt.until || state.typingActive || ctx?.ui?.composerTyping ||
      state.asleep || ctx?.alerts?.urgentActive || ctx?.lead?.openAsks > 0)) life.prompt = null;
  if (life.beat && (t >= life.beat.until || !ready || life.beat.base !== clip ||
      (state.voiceActive && life.beat.clip !== "listen_tilt") || state.typingActive || ctx?.ui?.composerTyping)) life.beat = null;
  if (!ready || life.beat || state.typingActive || ctx?.ui?.composerTyping) return;
  const prompt = life.prompt;
  if (prompt && t < prompt.due) return;
  if (state.voiceActive && prompt?.clip !== "listen_tilt") return;
  if (!prompt && (life.next > 0 || life.rush || life.settle || traits.tension > .67)) return;
  if (prompt && (phone || (working &&
      !["read_closer", "caught_glance", "listen_tilt"].includes(prompt.clip)))) return;
  if (prompt?.cue === "hover" && !life.hovering) {
    life.prompt = null;
    return;
  }
  if (!prompt && !working) {
    const remaining = nextRestBoundary(ctx) - state.idleMs;
    if (remaining < 9100) return;
  }
  const name = prompt ? prompt.clip : chooseBeat(clip);
  life.prompt = null;
  if (!name || (name === life.last && prompt?.priority !== 3)) {
    if (!life.next) life.next = between(9000, 17000);
    return;
  }
  const duration = ACCENTS[name] || GESTURES[name];
  life.beat = { clip: name, base: clip, until: t + duration, seq: nextSeq(), cue: prompt?.cue };
  life.previous = life.last;
  life.last = name;
  life.changed = true;
  life.next = duration + (working ? between(31000, 56000) : between(19500, 36500));
  if (name === "desk_hello") life.greetingWait = 600000;
  if (name === "desk_stretch") traits.tension *= .4;
  if (name === "look_back") traits.curiosity *= .54;
}

function restStage() {
  return state.idleStageEpoch === state.idleEpoch ? state.idleStage : 0;
}

// Reference stages are 35/75/130/210/300 s by day, 90/150 s for sleep
// at night. Increased fatigue brings bedtime forward by at most 16 s.
function restTimes(ctx) {
  const night = isNight(ctx);
  const advance = Math.round(unit((traits.fatigue - (night ? .6 : .38)) * 1.65) * 16000);
  const sleepy = (night ? 90000 : 210000) - advance;
  return { night, sleepy, deep: (night ? 150000 : 300000) - advance,
    relax: 35000, pause: night ? 60000 : 75000, phone: 130000, down: sleepy - 31000 };
}

function nextRestBoundary(ctx) {
  const t = restTimes(ctx);
  const stage = restStage();
  if (stage < 1) return t.relax;
  if (stage < 2) return t.pause;
  if (stage < 3 && !t.night) return t.phone;
  if (state.slackingOnPhone) return t.down;
  return t.sleepy;
}

function canRest(ctx) {
  return state.brainPhase !== "working" && state.leadPhase === "idle" &&
    !state.voiceActive && !state.typingActive && !ctx?.ui?.composerTyping &&
    !ctx?.alerts?.urgentActive && !(ctx?.lead?.openAsks > 0);
}

function advanceIdleRoutine(ctx) {
  if (!canRest(ctx)) return null;
  const t = restTimes(ctx);
  const stage = restStage();
  const idle = state.idleMs;
  const plan = (name, priority, n, steps, extra) => ({
    id: "idle_" + name, priority, idleEpoch: state.idleEpoch, steps,
    delta: { idleStage: n, holdingPhone: false, slackingOnPhone: false, ...extra },
  });
  const putDown = () => state.holdingPhone ? [oneShotStep("phone_putdown", DUR.phone_putdown)] : [];
  const relax = () => loopStep("idle_relaxed", { crossfadeMs: 420 });
  if (idle >= t.deep && stage < 5) {
    return plan("deep", 16, 5, [...putDown(), loopStep("sleepy_deep", { crossfadeMs: 420 })],
      { asleep: true, deepAsleep: true });
  }
  if (idle >= t.sleepy && stage < 4) {
    return plan("sleepy", 15, 4, [...putDown(), loopStep("sleepy", { crossfadeMs: 420 })],
      { asleep: true, deepAsleep: false });
  }
  if (!t.night && idle >= t.phone && stage < 4) {
    if (idle >= t.down || (idle + 10000 >= t.down && stage < 3)) {
      if (state.slackingOnPhone || stage < 3) return plan("unwind", 14, 3, [...putDown(), relax()]);
    } else if (stage < 3) {
      return plan("phone", 14, 3, [oneShotStep("phone_hold", DUR.phone_hold), loopStep("phone_browse")],
        { holdingPhone: true, slackingOnPhone: true });
    }
  }
  if (idle >= t.pause && stage < 2) {
    const steps = putDown();
    const coffee = !t.night && !life.coffeeWait && state.idleBreakFlip % 2 === 0;
    if (idle < t.pause + 8000 && life.prompt?.clip !== "desk_hello") {
      const name = t.night ? (life.last === "desk_yawn" ? "eye_rub" : "desk_yawn") :
        coffee ? "coffee_sip" : "phone_glance";
      steps.push(oneShotStep(name, DUR[name] || GESTURES[name]));
    }
    return plan("pause", 13, 2, [...steps, relax()], { idleBreakFlip: state.idleBreakFlip + 1 });
  }
  if (idle >= t.relax && stage < 1) return plan("relax", 10, 1, [...putDown(), relax()]);
  return null;
}

// ---------------------------------------------------------------------------
// MixerState emission
// ---------------------------------------------------------------------------

function declareRailAlert() {
  state.breakout = { mode: "bleed", target: "rail-alert", reason: "rail-alert",
    durationMs: 2600, seq: ++state.breakoutSeq };
}

function allowsCue(assetId, ctx) {
  const list = ctx?.catalog?.particles;
  return ctx?.notifications?.autoCues !== false &&
    !ctx?.notifications?.disabled?.includes(assetId) &&
    (!Array.isArray(list) || list.includes(assetId));
}

function queueCue(assetId, ctx, options) {
  if (!allowsCue(assetId, ctx) || state.pendingCues.length >= 4 ||
      state.pendingCues.some(c => c.assetId === assetId)) return;
  state.pendingCues.push({ id: "cue_" + assetId, kind: "particle", assetId,
    anchor: "laptop#top", scale: .75, ttlMs: 1200, seq: ++state.cueSeq, ...options });
}

// The mark is authoritative. Scrubbing and lost marks stay silent.
function accentParticle(ctx, { clip, mark }) {
  const cur = state.queue[0];
  const beat = life.beat;
  if (clip === "coffee_sip" && cur.clip === clip && mark === "grab" && life.steamSeq !== cur.seq) {
    life.steamSeq = cur.seq;
    queueCue("steam", ctx, { anchor: "coffee", offset: [0, .105, 0], scale: .43, ttlMs: 1560 });
    return;
  }
  if (!beat || beat.clip !== clip || beat.played) return;
  const effect = clip === "desk_hello" && mark === "hello" ? "sparkle" :
    clip === "caught_glance" && mark === "caught" ? "sweat" :
    beat.cue === "question" && mark === "notice" ? "question" : "";
  if (!effect) return;
  beat.played = true;
  if (life.effectWait) return;
  life.effectWait = 7200;
  queueCue(effect, ctx, { anchor: "head#side", scale: .56, ttlMs: 1230 });
}

function buildMixerState(ctx) {
  const cur = state.queue[0];
  const beat = life.beat;
  const reaction = ADDITIVE_CLIPS.has(cur.clip);
  const overlay = reaction ? cur : beat && ACCENTS[beat.clip] ? beat : null;
  const body = reaction ? steadyStep() : beat && !overlay ? beat : cur;
  const sleeping = cur.clip === "sleepy" || cur.clip === "sleepy_deep";
  const expression = sleeping ? "idle_doze" : cur.expression || (state.leadPhase === "error" ? "cry" :
    ["replying", "tool", "permission"].includes(state.leadPhase) ? "focused" : "");
  const showSleep = sleeping && allowsCue("zzz", ctx);
  if (showSleep && (!state.wasAsleep || state.nowMs >= state.nextSleepSpawnMs)) {
    state.sleepSpawn = { id: "sleep_zzz", kind: "particle", assetId: "zzz", ttlMs: 2400,
      scale: .62, anchor: "head#side", seq: ++state.sleepSpawnSeq };
    state.nextSleepSpawnMs = state.nowMs + 4100;
  } else if (!showSleep && state.wasAsleep) {
    state.sleepSpawn = { id: "sleep_zzz", action: "despawn", seq: ++state.sleepSpawnSeq };
  }
  state.wasAsleep = showSleep;
  const gazeKey = cur.gaze?.target === "dir" ? [cur.gaze.x, cur.gaze.y, cur.gaze.weight].join(",") : cur.gaze;
  const key = [body.clip, body.seq, overlay?.clip, overlay?.seq, gazeKey, expression, sleeping].join("|");
  if (key === state.emittedKey && !state.pendingCues.length && !state.sleepSpawn && !state.breakout) return null;
  state.emittedKey = key;
  const base = { clip: body.clip, loop: Boolean(body.loop),
    crossfadeMs: body.crossfadeMs ?? 300, ease: "inOut" };
  if (body.seq > 0) base.seq = body.seq;
  const out = { base, overlays: [], nextTickMs: TICK_MS };
  if (overlay) out.overlays.push({
    id: reaction ? "reaction" : "accent", clip: overlay.clip, loop: false,
    fadeInMs: reaction ? 140 : 180, fadeOutMs: 240, ease: "inOut", seq: overlay.seq,
  });
  if (cur.gaze) out.gaze = cur.gaze;
  if (expression) out.expression = expression;
  if (sleeping) out.reflex = { blink: "off" };
  if (state.sleepSpawn || state.pendingCues.length) {
    out.spawns = state.pendingCues.splice(0);
    if (state.sleepSpawn) out.spawns.unshift(state.sleepSpawn);
    state.sleepSpawn = null;
  }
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
  const first = !state.initialized;
  const before = state.queue[0]?.clip;
  const epoch = state.idleEpoch;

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

    state.voiceActive = state.ctxVoiceActive === true;
    state.typingActive = state.ctxTypingActive === true;
    state.typingSurface = state.typingActive ? String(ctx.input.typing.surface ?? "") : "";
    if (state.brainPhase !== "working") {
      if (state.voiceActive) state.queue = [loopStep("idle", { gaze: "camera" })];
      else if (state.typingSurface === "companion-messenger") {
        state.holdingPhone = true;
        state.queue = [loopStep("phone_browse")];
      }
    }
    restoreCharacter(ctx);

    // Commit any stale pendingLaptopSwap silently on cold start (no bow on initial load).
    if (ctx?.pendingLaptopSwap) {
      commitSwapImmediately(ctx, now);
    }
  } else {
    ageCharacter(dt, ctx);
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

  // Resolve the swap mark during arbitration. Cosmetic marks follow final pose selection.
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

    notice(ev.kind, payload);
    switch (ev.kind) {
      case "clip:mark": {
        if (payload.clip === state.queue[0]?.clip && isLaptopSwapClip(payload.clip) && payload.mark === "swap_laptop") {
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
        const reported = finite(payload.idleMs);
        if (canRest(ctx) && reported !== undefined && epoch === state.idleEpoch) {
          state.idleMs = Math.max(state.idleMs, reported - dt);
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
    const taps = knocks.map(cand => cand.steps[0]);
    for (let i = 1; i < taps.length; i++) {
      if (taps[i].clip === "sleepy_startle" || taps[i].clip === "wakeup_jolt") {
        taps[i] = oneShotStep("knock_startle", DUR.knock_startle, { gaze: taps[i].gaze });
      }
    }
    bestCandidate.steps = [...taps, steadyStep()];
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
  }

  if (canRest(ctx) && epoch === state.idleEpoch) {
    state.idleMs += dt;
    const idle = advanceIdleRoutine(ctx);
    if (idle) enqueueCandidate(idle, now, ctx);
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

  const cur = state.queue[0];
  if (before !== cur.clip && (!first || isTimedStep(cur))) {
    afterAction(before, cur.clip);
    if (GESTURES[cur.clip]) {
      life.previous = life.last;
      life.last = cur.clip;
      life.next = GESTURES[cur.clip] + between(19000, 34000);
    }
    if (cur.clip === "coffee_sip") {
      life.coffeeWait = 420000;
      traits.fatigue = unit(traits.fatigue - .13);
    }
    if (cur.clip === "phone_browse" && state.slackingOnPhone) life.next = between(7500, 17000);
    if (cur.clip === "idle_relaxed" && before === "phone_putdown" && restStage() === 3) {
      suggest(traits.fatigue > .48 ? "desk_yawn" : "eye_rub", 3400, 3700);
    }
  }
  directCharacter(ctx, cur);
  for (const ev of batch) if (ev?.kind === "clip:mark" && ev.payload) accentParticle(ctx, ev.payload);
  saveCharacter(ctx);
  return buildMixerState(ctx);
}
