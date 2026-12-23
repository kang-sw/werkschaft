// Contract spine for the pack-replaceable companion state machine.
//
// A pack's state-machine.js and the built-in engine both export
// onEvent(event, ctx) and tick(dtMs, ctx), each returning a CompanionIntent or
// null (null falls through to the built-in engine). The host builds ctx and
// event from allowlisted metadata only and validates every returned intent;
// scripts run inside an opaque-origin bridge iframe's blob: module Worker.

export type LeadPhase = "thinking" | "tool" | "replying" | "permission" | "error" | "idle";
export type BrainPhase = "working" | "waiting_subagent" | "bg_job" | "idle";
export type ToolKind = "none" | "read" | "edit" | "exec" | "search" | "mcp" | "other";
export type HoverZone = "none" | "stage" | "rail" | "composer" | "whiteboard";
export type TimeOfDay = "morning" | "afternoon" | "evening" | "night";
export type InputSource = "browser" | "desktop" | "none";
export type InputSurface = "main-composer" | "companion-messenger" | "whiteboard" | "none";
export const ROUTE_KINDS = ["board", "convo", "overview", "settings", "studio", "other"] as const;
export const WINDOW_MODES = ["docked", "bottom", "scene-front", "menu-slot", "menu-full"] as const;
export const WEATHER_KINDS = ["clear", "partly_cloudy", "overcast", "fog", "rain", "thunderstorm", "snow", "unknown"] as const;
export const SCENE_KINDS = ["cloud", "ocean", "midwater", "meadow", "city", "forest", "earth", "colosseum", "moraine", "unknown"] as const;
export const TIME_PRESETS = ["auto", "day", "golden", "blue", "unknown"] as const;
export const ALERT_URGENCIES = ["normal", "alarm"] as const;
export const BRAIN_STATES = ["work_start", "subagent", "idle"] as const;
export const POINTER_ACTIONS = ["hover", "click", "poke"] as const;
export const MIXER_EASES = ["linear", "in", "out", "inOut"] as const;
export type MixerEase = typeof MIXER_EASES[number];
export type RouteKind = typeof ROUTE_KINDS[number];
export type MixerLayer = {
  clip: string;
  section?: string;
  startSec?: number;
  endSec?: number;
  loop?: boolean;
  speed?: number;
  weight?: number;
  crossfadeMs?: number;
  fadeInMs?: number;
  fadeOutMs?: number;
  ease?: "linear" | "in" | "out" | "inOut";
  seq?: number;
};
export type MixerOverlay = MixerLayer & { id: string };
/** Identity-only seam until the spawn renderer is installed. */
export type SpawnAnchor = string | ["midpoint", string, string];
export type CompanionSpawn = {
  id: string;
  action?: "spawn" | "despawn";
  kind?: "sticker" | "particle";
  assetId?: string;
  anchor?: SpawnAnchor;
  offset?: [number, number, number];
  scale?: number;
  ttlMs?: number;
};
export type MixerSpawn = CompanionSpawn & { seq: number };
export type ReflexMode = "auto" | "off" | "on";
export type Knock = { kind: "knock_startle" | "wakeup_jolt" | "annoyed_tap"; count: number; dirX?: number; dirY?: number };
export type DirectionalGazeTarget = {
  target: "dir";
  x: number;
  y: number;
  weight?: number;
};
export type GazeTarget = string | DirectionalGazeTarget;
export type MixerState = {
  breakout?: { mode: "bleed" | "roam" | "docked"; target?: string; reason?: string; durationMs?: number; seq: number };
  reflex?: { blink?: ReflexMode; saccade?: ReflexMode };
  base?: MixerLayer | null;
  overlays?: MixerOverlay[];
  gaze?: GazeTarget;
  expression?: string;
  spawns?: MixerSpawn[];
  nextTickMs?: number;
};
export type MixerFallback = { fallback: true };
export type MixerUpdate = MixerState | MixerFallback;
export type StateMachineContract = "legacy" | "update";
export type MemoryWrite = { schema: 1; value: Record<string, unknown>; ttlMs?: number };
export type MemorySnapshot = { schema: 1; value: Record<string, unknown>; savedAtMs: number };
/** Only the trusted host keeps the absolute deadline. A null commit clears the slot. */
export type MemoryCommit = { write: MemoryWrite; snapshot: MemorySnapshot; expiresAtMs: number } | null;
export type UpdateContext = Omit<StateMachineContext, "builtin"> & {
  swapLaptop(): void;
  setMemory?(payload: MemoryWrite | null): void;
};
export type StateMachineUpdate = (dtMs: number, events: StateMachineEvent[], ctx: UpdateContext) => MixerUpdate | null | undefined;
export type VoiceStage = "idle" | "recording" | "transcribing" | "refining";

export const LEAD_PHASES: readonly LeadPhase[] = ["thinking", "tool", "replying", "permission", "error", "idle"];
export const BRAIN_PHASES: readonly BrainPhase[] = ["working", "waiting_subagent", "bg_job", "idle"];
export const TOOL_KINDS: readonly ToolKind[] = ["none", "read", "edit", "exec", "search", "mcp", "other"];
export const HOVER_ZONES: readonly HoverZone[] = ["none", "stage", "rail", "composer", "whiteboard"];
export const TIMES_OF_DAY: readonly TimeOfDay[] = ["morning", "afternoon", "evening", "night"];
export const INPUT_SOURCES: readonly InputSource[] = ["browser", "desktop", "none"];
export const INPUT_SURFACES: readonly InputSurface[] = ["main-composer", "companion-messenger", "whiteboard", "none"];
export const VOICE_STAGES: readonly VoiceStage[] = ["idle", "recording", "transcribing", "refining"];

export type VoiceActivityState = {
  active: boolean;
  stage: VoiceStage;
  source: InputSource;
  surface: InputSurface;
};

export type TypingActivityState = {
  active: boolean;
  lastTypedMs: number;
  source: InputSource;
  surface: InputSurface;
};

export type InputActivityContext = {
  voice: VoiceActivityState;
  typing: TypingActivityState;
};

export type BrainContext = {
  phase: BrainPhase;
  runningSubagents: number;
  runningExecJobs: number;
};

/**
 * A prop reference: a bare prop ID, or the built-in scenario prop object
 * (dashboard-companion-builtins.js subagent/mail beats). Every field is an ID
 * string; the host drops unknown keys.
 */
export type CompanionPropSpec = {
  id: string;
  motion?: string;
  action?: string;
  from?: string;
  to?: string;
};
export type CompanionProp = string | CompanionPropSpec;

export type CompanionIntentStep = {
  ms: number;
  pose?: string;
  expression?: string;
  gesture?: string;
  gaze?: string;
  fx?: string;
  clip?: string;
  stage?: string;
  prop?: CompanionProp;
  /** Input accepts one spawn object or an array; validated output is always an array. */
  spawn?: CompanionSpawn[];
};

export type CompanionIntent = {
  /**
   * Optional bookkeeping label (timing-ID shaped). The host uses it as the
   * runner entry id, so a built-in scenario id (for example the reply beat)
   * keeps the runner's id-keyed behavior.
   */
  id?: string;
  pose?: string;
  expression?: string;
  gesture?: string;
  gaze?: string;
  fx?: string;
  /** Optional v2 clip ID from the pack's clips-v2 / manifest catalog. */
  clip?: string;
  durationMs?: number;
  /** Sanitized by the 140-code-point quip rule. */
  speech?: string;
  /** Host clamps script intents to SCRIPT_PRIORITY_MIN..SCRIPT_PRIORITY_MAX. */
  priority?: number;
  stage?: string;
  prop?: CompanionProp;
  /** Input accepts one spawn object or an array; validated output is always an array. */
  spawn?: CompanionSpawn[];
  steps?: CompanionIntentStep[];
};

export type StateMachineContext = {
  memory?: MemorySnapshot;
  apiVersion: 1;
  lead: {
    sessionId: string;
    harness: string;
    model: string;
    phase: LeadPhase;
    openAsks: number;
    runningSubagents: number;
    inactive: boolean;
    lastToolKind: ToolKind;
  };
  rail: {
    pendingApprovals: number;
    failures: number;
    completions: number;
    activeSessions: number;
  };
  ui: {
    composerTyping: boolean;
    scrollVelocity: number;
    windowMode: string;
    clockMs: number;
    timeOfDay: TimeOfDay;
    /**
     * Replay-only: true when clockMs is a replay UTC epoch rather than a
     * local wall clock. Emitted by buildContext only for replay clocks so
     * worker-local helpers (ctx.builtin hourRange guards) derive the same
     * hour as ui.timeOfDay; ordinary contexts omit it entirely.
     */
    utcClock?: boolean;
    hover: HoverZone;
    routeKind?: RouteKind;
    focused?: boolean;
    visible?: boolean;
    away?: boolean;
  };
  messenger: {
    unreadCount: number;
    open?: boolean;
  };
  alerts?: { activeCount: number; activeAlarmCount: number; urgentActive: boolean; lastUrgency: "normal" | "alarm" };
  scenery?: {
    sceneKind: typeof SCENE_KINDS[number]; weatherKind: typeof WEATHER_KINDS[number];
    cloudCover: number; precipitation: number; timeOfDayPreset: typeof TIME_PRESETS[number];
  };
  notifications?: { autoCues: boolean; disabled: string[] };
  pendingLaptopSwap?: boolean;
  catalog: {
    clips: string[];
    expressions: string[];
    gestures: string[];
    stickers?: string[];
    particles?: string[];
  };
  rngSeed: number;
  brain?: BrainContext;
  input?: InputActivityContext;
  /** Worker-local helpers only; never crosses postMessage. */
  builtin?: StateMachineModule;
};

export type StateMachineEvent =
  | { kind: "brain:phase"; atMs: number; payload: { prev: BrainPhase; next: BrainPhase; runningSubagents: number; runningExecJobs: number } }
  | { kind: "lead:state_change"; atMs: number; payload: { phase: LeadPhase; inactive: boolean } }
  | { kind: "lead:tool_activity"; atMs: number; payload: { toolKind: ToolKind; runningSubagents: number } }
  | { kind: "lead:turn_done"; atMs: number; payload: { phase: LeadPhase } }
  | { kind: "lead:error"; atMs: number; payload: { failures: number } }
  | { kind: "lead:permission_wait"; atMs: number; payload: { openAsks: number; pendingApprovals: number } }
  | { kind: "rail:other_session"; atMs: number; payload: { pendingApprovals: number; failures: number; completions: number; activeSessions: number } }
  | { kind: "ui:window_mode"; atMs: number; payload: { windowMode: string } }
  | { kind: "ui:scroll"; atMs: number; payload: { scrollVelocity: number } }
  | { kind: "ui:pointer"; atMs: number; payload: { hover: HoverZone; action?: "hover" | "click" | "poke"; knock?: Knock } }
  | { kind: "ui:idle"; atMs: number; payload: { idleMs: number } }
  | { kind: "user:voice_activity"; atMs: number; payload: VoiceActivityState }
  | { kind: "user:typing_activity"; atMs: number; payload: TypingActivityState }
  | { kind: "messenger:unread"; atMs: number; payload: { unreadCount: number } }
  | { kind: "alert:fired"; atMs: number; payload: { urgency: "normal" | "alarm"; activeCount: number } }
  | { kind: "alert:dismissed"; atMs: number; payload: { activeCount: number } }
  | { kind: "alarm:state"; atMs: number; payload: { armedCount: number } }
  | { kind: "messenger:open" | "messenger:close"; atMs: number; payload: Record<string, never> }
  | { kind: "messenger:read"; atMs: number; payload: { unreadCount: number } }
  | { kind: "ui:route_change"; atMs: number; payload: { routeKind: RouteKind } }
  | { kind: "ui:focus_change"; atMs: number; payload: { focused: boolean } }
  | { kind: "session:compacted" | "session:streaming" | "mail:sent" | "mail:received" | "daemon:reloaded"; atMs: number; payload: Record<string, never> }
  | { kind: "user:message_send"; atMs: number; payload: { surface: InputSurface } }
  | { kind: "brain:state"; atMs: number; payload: { state: "work_start" | "subagent" | "idle" } }
  | { kind: "session:switch"; atMs: number; payload: { changed: boolean } }
  | { kind: "clip:mark"; atMs: number; payload: { clip: string; mark: string; timeSec: number } }
  | { kind: "timer:tick"; atMs: number; payload: { dtMs: number } };

export type StateMachineEventKind = StateMachineEvent["kind"];

/** Strict per-kind payload allowlist; unlisted keys are stripped before postMessage. */
export const EVENT_PAYLOAD_KEYS: { readonly [K in StateMachineEventKind]: readonly string[] } = {
  "brain:phase": ["prev", "next", "runningSubagents", "runningExecJobs"],
  "lead:state_change": ["phase", "inactive"],
  "lead:tool_activity": ["toolKind", "runningSubagents"],
  "lead:turn_done": ["phase"],
  "lead:error": ["failures"],
  "lead:permission_wait": ["openAsks", "pendingApprovals"],
  "rail:other_session": ["pendingApprovals", "failures", "completions", "activeSessions"],
  "ui:window_mode": ["windowMode"],
  "ui:scroll": ["scrollVelocity"],
  "ui:pointer": ["hover", "action", "knock"],
  "ui:idle": ["idleMs"],
  "user:voice_activity": ["active", "stage", "source", "surface"],
  "user:typing_activity": ["active", "lastTypedMs", "source", "surface"],
  "messenger:unread": ["unreadCount"],
  "alert:fired": ["urgency", "activeCount"],
  "alert:dismissed": ["activeCount"],
  "alarm:state": ["armedCount"],
  "messenger:open": [], "messenger:close": [], "messenger:read": ["unreadCount"],
  "ui:route_change": ["routeKind"], "ui:focus_change": ["focused"],
  "session:compacted": [], "session:streaming": [], "mail:sent": [], "mail:received": [], "daemon:reloaded": [],
  "user:message_send": ["surface"], "brain:state": ["state"],
  "session:switch": ["changed"], "clip:mark": ["clip", "mark", "timeSec"],
  "timer:tick": ["dtMs"],
};

export type StateMachineModule = {
  onEvent(event: StateMachineEvent, ctx: StateMachineContext): CompanionIntent | null;
  tick(dtMs: number, ctx: StateMachineContext): CompanionIntent | null;
};

/**
 * Built-in scenario table entry: the shape of
 * dashboard-companion-builtins.js "scenarios" values (and pack manifest
 * scenario overrides). Fields the engine does not read pass through.
 */
export type BuiltinScenario = {
  on?: string | string[];
  priority?: number;
  cooldownMs?: number;
  durationMs?: number;
  disabled?: boolean;
  when?: { routeKind?: string; pose?: string; idleMs?: number; streak?: number; windowMs?: number; hourRange?: [number, number] };
  pose?: string;
  expression?: string;
  gesture?: string;
  gaze?: string;
  fx?: string;
  stage?: string;
  prop?: CompanionProp;
  /** Input accepts one spawn object or an array; validated output is always an array. */
  spawn?: CompanionSpawn[];
  steps?: Array<Partial<CompanionIntentStep> & { ms: number }>;
};
export type BuiltinScenarioTable = { [id: string]: BuiltinScenario };

/** Closed diagnostic codes shared by host events and startup fallback results. */
export type HostFallbackReason =
  | "bridge-timeout" | "worker-start-timeout" | "init-timeout" | "hard-stall"
  | "call-timeout" | "self-budget" | "handler-throw"
  | "protocol-no-duration" | "protocol-error" | "invalid-intent" | "invalid-mixer-state"
  | "script-oversize" | "bridge-hello-failed" | "worker-ready-failed";

// Arbitration and budgets.
export const API_VERSION = 1;
export const SCRIPT_PRIORITY_MIN = 1;
export const SCRIPT_PRIORITY_MAX = 55;
/** dashboard-companion-scenarios.js directedPriority; scripts stay strictly below. */
export const DIRECTED_PRIORITY = 62;
export const QUIP_LIMIT = 140;
export const SELF_BUDGET_MS = 15;
/**
 * The pack script's own init window: from the Worker's "booted" report (its
 * bootstrap ran and the script import is next) to its "ready".
 */
export const INIT_TIMEOUT_MS = 1500;
/**
 * Sandbox startup before that window opens: the bridge frame's load and hello
 * plus the Worker spawn and bootstrap, which is host and browser work the
 * script does not control, so it is never charged to the script; missing it
 * still falls back. The host counts responsive main-thread time against it.
 */
export const BRIDGE_STARTUP_TIMEOUT_MS = 2000;
/** Ceiling for the adaptive cold-start budget a live host may request (ticket 261222 (6549)). */
export const BRIDGE_STARTUP_TIMEOUT_MAX_MS = 5000;
export const CALL_TIMEOUT_MS = 150;
export const HARD_STALL_MS = 1000;
export const STRIKE_LIMIT = 5;
export const TICK_INTERVAL_MS = 250;
export const UPDATE_INTERVAL_MS = 50;
export const UPDATE_EVENTS_MAX = 32;
/** Replay-only stepUpdate bound: all injected events (<=64) plus clip:mark feedback (<=64). Real-time queue/ticker batches keep UPDATE_EVENTS_MAX. */
export const REPLAY_UPDATE_EVENTS_MAX = 128;
export const UPDATE_ACK_MS = 1000;
export const SCRIPT_MAX_BYTES = 65536;

// Host <-> bridge iframe <-> Worker protocol. The bridge relays verbatim in
// both directions; the host accepts only messages whose event.source is the
// bridge iframe's contentWindow and whose generationId is the active one.
export type HostToBridge =
  | {
      type: "init";
      generationId: number;
      /** Pack state-machine.js text, or "" to run the built-in engine only. */
      scriptText: string;
      initialCtx: StateMachineContext;
      /** Merged scenario table backing ctx.builtin inside the Worker. */
      builtinScenarios: BuiltinScenarioTable;
      /** Replay-only deterministic Math.random seed for the Worker realm; absent for live loads, which keep the native random. */
      rngSeed?: number;
    }
  | { type: "event"; generationId: number; seq: number; event: StateMachineEvent; ctx: StateMachineContext }
  | { type: "tick"; generationId: number; seq: number; dtMs: number; ctx: StateMachineContext }
  | { type: "update"; generationId: number; seq: number; dtMs: number; events: StateMachineEvent[];
      ctx: StateMachineContext; ack: boolean; pendingEpoch?: number }
  /** Test/diagnostic probe: the Worker answers with a "probe" reply describing its globals. */
  | { type: "probe"; generationId: number; seq: number }
  | { type: "dispose"; generationId: number };

export type WorkerProbe = {
  origin: string;
  /** typeof of each neutered or absent global, keyed by name. */
  globals: { [name: string]: string };
};

export type BridgeToHost =
  /**
   * generationId 0 is the bridge's own hello: posted once its listener is
   * installed (ok: true) or, from the daemon's stand-in page, when the bridge
   * module is unavailable (ok: false). The host posts "init" only after it.
   */
  | { type: "ready"; generationId: number; ok: boolean; error?: string; durationMs: number; contract?: StateMachineContract }
  /**
   * The Worker's bootstrap is running and about to import the pack script;
   * the host starts the INIT_TIMEOUT_MS window here.
   */
  | { type: "booted"; generationId: number }
  /**
   * error: the handler threw (a strike). protocolError: the Worker could not
   * hand the return value over (for example it is not structured-cloneable),
   * a protocol violation like a wrong-typed intent.
   */
  | { type: "result"; generationId: number; seq: number; intent: unknown; durationMs: number; error?: string; protocolError?: string }
  | { type: "update-result" | "alive"; generationId: number; seq: number; durationMs: number;
      state?: unknown; error?: string; protocolError?: string; swapLaptop?: boolean; pendingEpoch?: number;
      memory?: MemoryWrite | null }
  | { type: "probe"; generationId: number; seq: number; probe: WorkerProbe };

/** Names of the generated ES modules the daemon serves (frontend/src/<stem>.ts entries). */
export const BRIDGE_MODULE = "companion-state-machine-bridge.mjs";
export const HOST_MODULE = "companion-state-machine.mjs";
