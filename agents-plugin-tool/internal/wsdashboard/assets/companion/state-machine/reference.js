// Companion state machine: reference starter.
//
// This script reproduces the companion's built-in reactions one to one, so a
// pack can start from it and change only what it wants. It has no imports
// and calls no host helper.
//
// Contract
//   export function onEvent(event, ctx) -> intent | null
//   export function tick(dtMs, ctx)     -> intent | null
//   null means "no opinion": the host plays its built-in reaction instead.
//
// An intent is a plain object:
//   { id, priority, steps: [{ ms, pose, expression, gesture, gaze, fx, clip, stage, prop }] }
//   (or the same beat fields at the top level plus durationMs, and an
//   optional speech line of at most 140 characters).
// The host validates every intent: priority is clamped to 1..55, unknown
// clip / expression / gesture names are dropped with a warning, and a
// wrong-typed field rejects the intent. Alerts that outrank the script band
// (questions waiting, errors, finished turns, returning helpers, new mail,
// dragging) are always played by the host; the script still receives those
// events so it can keep its own state.
//
// Declarative update alternative (preferred when exported):
//   export function update(dtMs, events, ctx) -> MixerState | null | undefined
//   { base?, overlays?, gaze?, expression?, spawns?, nextTickMs? }
// This starter keeps the legacy exports below. Add update to take authority;
// retain onEvent/tick for older hosts, which fall back on update-only scripts.
// update runs at 20 Hz, pauses while hidden/collapsed, and gets elapsed dtMs
// plus queued metadata events on wake. A null/undefined return holds the last
// state; no reply is sent for a plain hold, but a clean hold that requested
// a laptop swap or a memory write still replies so the host can commit it
// (a holding script otherwise sends only a 1 Hz liveness reply).
// { fallback: true } yields to built-ins until the next state.
// A layer is { clip, section?, startSec?, endSec?, loop?, speed?, weight?,
//   crossfadeMs?, fadeInMs?, fadeOutMs?, ease?, seq? }; overlays require id
// and allow at most four. clip is a catalog Clip V2 key or std:motion/<key>.
// Omitted base delegates to passive selection; base:null is procedural neutral.
// Identity (id, clip, section/range, seq) preserves playback on repeated states.
// Change seq to replay a one-shot. Named sections run mark-to-next-mark/end;
// numeric ranges clamp to duration, loop:true wraps that range. speed:0 freezes.
// Weight/speed changes ramp over crossfadeMs (default 200); ease is linear,
// in, out or inOut. Clip masks/blend modes stay authored in the clip.
// update has no priority cap, urgent replay, speech, fx or ctx.builtin.
// Metadata events include alert:fired/dismissed, alarm:state, messenger:
// open/close/read/unread, ui:pointer/scroll/window_mode/route_change/focus_change,
// session:compacted/streaming/switch, mail:sent, daemon:reloaded,
// user:message_send, brain:state and clip:mark. Payloads contain only bounded
// counts, booleans and enums; clip:mark carries pack timing IDs and timeSec.
// ctx adds alerts, messenger.open, ui route/focus/visibility/away, scenery and
// pendingLaptopSwap. On session:switch, the host keeps the old laptop visible.
// On your chosen clip:mark, call ctx.swapLaptop(): its Worker-local request
// commits accent+variant together only after a clean, clonable update return,
// including hold. A stale reply cannot commit a newer switch. Hidden laptop or
// 1500ms from the first pending switch commits automatically. Studio logs the
// same helper and pending flag without adding a laptop mesh.
// Ephemeral memory (optional; host RAM plus a daemon RAM mirror, no disk):
//   ctx.memory is { schema: 1, value, savedAtMs } when a previous tick (or
//   a pre-refresh snapshot) set one and it has not expired; the member is
//   omitted entirely otherwise. Always guard reads (ctx.memory?.value).
//   ctx.setMemory?.({ schema: 1, value: { count: 1 }, ttlMs: 60000 })
// commits like swapLaptop, only after a clean update return including
// hold; the last call in a tick wins, and ctx.setMemory?.(null) clears it.
// value is a plain JSON object (depth <= 4; your write envelope and the
// host-stamped snapshot must EACH independently fit within 1024 UTF-8
// serialized bytes, no __proto__/constructor/prototype keys); ttlMs is
// optional, must be in (0, 1800000], and defaults to 1800000. Invalid
// calls drop with a warning, never a strike. The slot is keyed by pack
// plus the local principal only: never key it by session IDs or
// conversation content, and never add a persistent browser identifier.
// Memory binds to the primary live conductor only: the default/fallback
// conductor and Rig Studio never read or write the slot.
// spawns require id and seq and dedupe by that pair (at most 16 per state).
//
// Spawns and clip:mark
//   clip:mark { clip, mark, timeSec } fires when playback passes a Clip V2
//   ["mark", name] cue. update scripts get it in their event batch; legacy
//   onEvent scripts get one call per mark. This starter returns null for it.
//   Older hosts never send it, so treat it as optional.
//   A spawn is a host-rendered 2D accent:
//     { id, kind: "sticker"|"particle", assetId, anchor?, offset?, scale?,
//       ttlMs, action?: "spawn"|"despawn" }
//   assetId is ctx.catalog.stickers (pack stickers) for a sticker, or
//   ctx.catalog.particles (14 built-in comic-bubble presets) for a particle;
//   both lists may be absent on older hosts. anchor is a bone or socket name
//   (palm_r, head#top, head#side, laptop#top, ...) or ["midpoint", a, b];
//   camera is refused. An omitted anchor takes the preset default. offset is
//   metres clamped to +-0.5, scale 0.25..4, ttlMs 100..10000 (required for
//   spawn). Legacy intents take spawn (one entry or up to 4) on the intent or
//   a step; update scripts use spawns[]. A spawn despawns at its ttlMs or when
//   the base layer changes. Older hosts ignore the intent field.
//
// Editing
//   Each SCENARIOS entry is one reaction. `on` names its trigger (see
//   TRIGGERS below), `priority` orders reactions that share a trigger,
//   `cooldownMs` blocks a repeat, and the beat is either the flat fields
//   (pose, expression, gesture, gaze, fx, stage, prop) shown for
//   `durationMs` (default 1000), or a `steps` list played in order, where each
//   step's fields override the entry's own.
//   Optional `when` guards: idleMs (minimum idle time), streak + windowMs
//   (fire only on the Nth trigger within the window, default 4000 ms) and
//   hourRange [start, end) in local hours (wrapping past midnight when
//   start > end). Set `disabled: true` to switch an entry off.

// Pack authors can opt into stock wave/point/headrub/coffee/cheer gestures
// by setting gesture to the clip name once polished for their pack.
export const SCENARIOS = {
  idle_roam: {
    on: ["session.idle", "idle.long"],
    priority: 5,
    cooldownMs: 5000,
    durationMs: 1250,
    pose: "stand",
    expression: "idle",
    gaze: "cursor",
    stage: "hop-bounce",
  },
  working_tatata: {
    on: "session.replying",
    priority: 10,
    durationMs: 1800,
    pose: "typing",
    expression: "focused",
    gaze: "scan",
  },
  attention_point: {
    on: "ask.open",
    priority: 65,
    cooldownMs: 900,
    durationMs: 2400,
    pose: "stand",
    gaze: "whiteboard-ask",
    stage: "hop-bounce",
    fx: "alert",
  },
  // Host-only trigger: a poke on the companion never reaches the script.
  startled_poke: {
    on: "user.poke",
    priority: 45,
    durationMs: 550,
    pose: "stand",
    stage: "squash-pop",
    fx: "shock",
  },
  // Host-only trigger: dragging the companion.
  drag_dangle: {
    on: "user.drag",
    priority: 100,
    durationMs: 0,
    pose: "dangle",
    stage: "pendulum-drag",
  },
  gloom_fail: {
    on: "session.error",
    priority: 70,
    cooldownMs: 1000,
    durationMs: 2100,
    pose: "stand",
    expression: "cry",
    gaze: "down",
  },
  celebrate_done: {
    on: "session.celebrate",
    priority: 60,
    cooldownMs: 1000,
    durationMs: 1400,
    pose: "stand",
    expression: "happy",
    stage: "double-hop",
    fx: "sparkle",
  },
  subagent_dispatch: {
    "on": "subagent.spawn",
    "priority": 55,
    "cooldownMs": 500,
    "pop": {
      "id": "agent_spawn",
      "at": "laptop"
    }
  },
  subagent_return: {
    "on": "subagent.done",
    "priority": 56,
    "cooldownMs": 500,
    "pop": {
      "id": "agent_done",
      "at": "laptop"
    }
  },
  // Host-only trigger: the session sent mail.
  mail_send: {
    "on": "mail.send",
    "priority": 54,
    "pop": {
      "id": "mail_sent",
      "at": "laptop"
    }
  },
  mailbox_bonk: {
    "on": "mail.recv",
    "priority": 57,
    "pop": {
      "id": "mail_new",
      "at": "laptop"
    }
  },
  global_session_done: {
    on: "global.session_done",
    priority: 52,
    durationMs: 1600,
    pose: "stand",
    expression: "happy",
    gaze: "rail-alert",
  },
  // Host-only trigger: the session's context was compacted.
  session_compacted: {
    on: "session.compacted",
    priority: 48,
    durationMs: 1600,
    pose: "stand",
    expression: "half_lid",
    stage: "settle-sigh",
  },
  // Host-only trigger: the viewed session changed.
  route_switch: {
    on: "route.switch",
    priority: 25,
    durationMs: 900,
    pose: "stand",
    expression: "idle",
    gaze: "cursor",
    stage: "hop-bounce",
  },
};

// TRIGGERS: how an incoming event becomes a scenario trigger.
//   lead:state_change   phase replying / idle / thinking / tool
//                       -> session.replying / session.idle / session.thinking / session.tool
//   lead:turn_done      -> session.celebrate
//   lead:permission_wait -> ask.open
//   lead:error          -> session.error
//   lead:tool_activity  runningSubagents went up -> subagent.spawn, down -> subagent.done
//   messenger:unread    unreadCount went up -> mail.recv
//   rail:other_session  completions went up -> global.session_done
//   ui:idle             -> idle.long (the host sends it after 45 s of idling)
//   brain:phase         -> null (available via ctx.brain; separate from ctx.lead)
//   user:voice_activity / user:typing_activity -> null (available via ctx.input)
// Other events (window mode, scroll, pointer, timer) trigger nothing here.
const PHASE_TRIGGERS = {
  replying: "session.replying",
  idle: "session.idle",
  thinking: "session.thinking",
  tool: "session.tool",
};

// Beat fields copied into each intent step.
const BEAT_FIELDS = ["pose", "expression", "gesture", "gaze", "fx", "clip", "stage", "prop"];

// ---------------------------------------------------------------------------
// Engine: compiles SCENARIOS once, then picks a reaction per trigger.
// ---------------------------------------------------------------------------

function own(object, key) {
  return object && Object.hasOwn(object, key) ? object[key] : undefined;
}

function finite(value) {
  return typeof value === "number" && Number.isFinite(value) ? value : undefined;
}

function copyProp(prop) {
  return typeof prop === "object" && prop !== null ? { ...prop } : prop;
}

// The beats of one entry: each step merged over the entry ({ ...entry, ...step }),
// or a single beat lasting durationMs. null when a beat has no usable ms.
function stepsOf(entry) {
  const beats = Array.isArray(entry.steps)
    ? entry.steps.map(step => ({ ...entry, ...step }))
    : [{ ...entry, ms: entry.durationMs ?? 1000 }];
  if (!beats.length) return null;
  const steps = [];
  for (const beat of beats) {
    if (finite(beat.ms) === undefined) return null;
    const step = { ms: beat.ms };
    for (const field of BEAT_FIELDS) {
      if (beat[field] !== undefined) step[field] = field === "prop" ? copyProp(beat[field]) : beat[field];
    }
    steps.push(step);
  }
  return steps;
}

// trigger -> entries, highest priority first.
const byTrigger = new Map();
// trigger -> longest streak any of its entries asks for.
const streakLimit = new Map();
for (const id of Object.keys(SCENARIOS)) {
  const data = SCENARIOS[id];
  if (!data || data.disabled) continue;
  // Notification pops are rendered by the host before script routing.
  if (data.pop && !["pose", "gesture", "expression", "gaze", "stage", "prop", "fx", "steps", "durationMs"].some(k => Object.hasOwn(data, k))) continue;
  const entry = { id, priority: data.priority ?? 0, cooldown: data.cooldownMs ?? 0, when: data.when, steps: stepsOf(data) };
  for (const trigger of Array.isArray(data.on) ? data.on : [data.on]) {
    if (!trigger) continue;
    if (!byTrigger.has(trigger)) byTrigger.set(trigger, []);
    byTrigger.get(trigger).push(entry);
    if (data.when?.streak) streakLimit.set(trigger, Math.max(streakLimit.get(trigger) || 0, data.when.streak));
  }
}
for (const list of byTrigger.values()) list.sort((a, b) => b.priority - a.priority);

// Runtime state: recent trigger times (streaks), last start per entry
// (cooldowns), and the counters seen in the last ctx.
const history = new Map();
const started = new Map();
let seen = null;

const UNDECIDED = "undecided";

// Guards. A guard this script cannot judge from ctx (routeKind, pose, or an
// idle time on an event that carries none) leaves the choice to the host.
function guardPasses(when, samples, now, idleMs, ctx) {
  if (!when) return true;
  if (when.routeKind || when.pose) return UNDECIDED;
  const needIdle = when.idleMs ?? 0;
  if (needIdle > 0) {
    if (idleMs === undefined) return UNDECIDED;
    if (idleMs < needIdle) return false;
  }
  if (when.streak && (!samples || samples.length < when.streak ||
      now - samples[samples.length - when.streak] > (when.windowMs ?? 4000))) return false;
  if (when.hourRange) {
    const hour = new Date(finite(ctx?.ui?.clockMs) ?? 0).getHours();
    const [start, end] = when.hourRange;
    if (!(start <= end ? hour >= start && hour < end : hour >= start || hour < end)) return false;
  }
  return true;
}

function react(trigger, now, idleMs, ctx) {
  const list = byTrigger.get(trigger);
  if (!list) return null;
  let samples = history.get(trigger);
  const limit = streakLimit.get(trigger);
  if (limit) {
    if (!samples) history.set(trigger, samples = []);
    samples.push(now);
    if (samples.length > limit) samples.shift();
  }
  for (const entry of list) {
    if (now - (started.get(entry.id) ?? -Infinity) < entry.cooldown) continue;
    const verdict = guardPasses(entry.when, samples, now, idleMs, ctx);
    if (verdict === UNDECIDED) return null;
    if (!verdict) continue;
    if (!entry.steps) return null;
    started.set(entry.id, now);
    return {
      id: entry.id,
      priority: entry.priority,
      steps: entry.steps.map(step => step.prop === undefined ? { ...step } : { ...step, prop: copyProp(step.prop) }),
    };
  }
  return null;
}

// -1, 0 or 1: how a counter moved since the last ctx (0 before the first one).
function moved(previous, next) {
  const value = finite(next);
  return previous === undefined || value === undefined ? 0 : Math.sign(value - previous);
}

function triggerOf(event) {
  const payload = event?.payload ?? {};
  switch (event?.kind) {
    case "lead:state_change": return own(PHASE_TRIGGERS, String(payload.phase)) ?? null;
    case "lead:turn_done": return "session.celebrate";
    case "lead:permission_wait": return "ask.open";
    case "lead:error": return "session.error";
    case "lead:tool_activity": {
      const step = moved(seen?.running, payload.runningSubagents);
      return step > 0 ? "subagent.spawn" : step < 0 ? "subagent.done" : null;
    }
    case "messenger:unread": return moved(seen?.unread, payload.unreadCount) > 0 ? "mail.recv" : null;
    case "rail:other_session": return moved(seen?.completions, payload.completions) > 0 ? "global.session_done" : null;
    case "ui:idle": return "idle.long";
    case "brain:phase": return null;
    case "user:voice_activity":
    case "user:typing_activity": return null;
    default: return null;
  }
}

// ctx is the state after the event; remember its counters for the next one.
function remember(ctx, event) {
  const payload = event?.payload ?? {};
  seen = {
    running: finite(ctx?.lead?.runningSubagents) ?? 0,
    unread: finite(ctx?.messenger?.unreadCount) ?? 0,
    completions: finite(ctx?.rail?.completions) ?? 0,
  };
  if (event?.kind === "lead:tool_activity") seen.running = finite(payload.runningSubagents) ?? seen.running;
  if (event?.kind === "messenger:unread") seen.unread = finite(payload.unreadCount) ?? seen.unread;
  if (event?.kind === "rail:other_session") seen.completions = finite(payload.completions) ?? seen.completions;
}

export function onEvent(event, ctx) {
  const trigger = triggerOf(event);
  remember(ctx, event);
  if (!trigger) return null;
  const idleMs = event.kind === "ui:idle" ? finite(event.payload?.idleMs) ?? 0 : undefined;
  return react(trigger, finite(event.atMs) ?? 0, idleMs, ctx);
}

// The host sends ui:idle on its own 45 s idle cadence, so the tick has
// nothing to start; it only keeps the remembered counters current.
export function tick(dtMs, ctx) {
  remember(ctx, null);
  return null;
}
