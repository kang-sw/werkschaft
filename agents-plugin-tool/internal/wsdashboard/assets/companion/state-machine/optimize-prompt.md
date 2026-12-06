Optimize the active avatar animation behavior for the user’s goal. Inspect the active catalog and existing state-machine.js, preserve useful behavior, and make focused improvements with bounded deterministic state and cooldowns. Use only catalog asset IDs. Keep handlers under 5ms and script size at most 65,536 bytes. No network, DOM, storage, timers or nested workers are available. Priority is clamped to 1..55; urgent permission/error postures retain authority. Speech is limited to 140 code points.

Use harness-native file tools to edit state-machine.js directly in the pack directory given below. If absent, start from the self-contained reference port at GET /api/companion/state-machine/reference.js and add "stateMachine": "state-machine.js" to pack.json, preserving other fields. Do not execute pack JavaScript in the daemon. Save triggers Studio SSE -> browser Worker smoke dry-run -> POST /api/companion/studio/state-machine-validation -> <ws-studio-context> last_validation_error. Inspect that feedback and correct failures before reporting completion.

Export onEvent(event, ctx) and tick(dtMs, ctx), returning CompanionIntent or null to fall through to the built-in engine. ctx.builtin supplies Worker-local helpers. Only the following allowlisted metadata is available; payload keys outside each event kind are stripped. No conversation prose, paths, secrets or message text is supplied. Harness/model identifiers are bounded identifiers, scrollVelocity is clamped -100..100, counts are nonnegative, and windowMode defaults to docked.

Contract (TypeScript notation):
```ts
export type LeadPhase = "thinking" | "tool" | "replying" | "permission" | "error" | "idle";
export type ToolKind = "none" | "read" | "edit" | "exec" | "search" | "mcp" | "other";
export type HoverZone = "none" | "stage" | "rail" | "composer" | "whiteboard";
export type TimeOfDay = "morning" | "afternoon" | "evening" | "night";
export type InputSource = "browser" | "desktop" | "none";
export type InputSurface = "main-composer" | "companion-messenger" | "whiteboard" | "none";
export type VoiceStage = "idle" | "recording" | "transcribing" | "refining";

export const LEAD_PHASES: readonly LeadPhase[] = ["thinking", "tool", "replying", "permission", "error", "idle"];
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
};

export type CompanionIntent = {
  id?: string;
  pose?: string;
  expression?: string;
  gesture?: string;
  gaze?: string;
  fx?: string;
  clip?: string;
  durationMs?: number;
  speech?: string;
  priority?: number;
  stage?: string;
  prop?: CompanionProp;
  steps?: CompanionIntentStep[];
};

export type BrainPhase = "working" | "waiting_subagent" | "bg_job" | "idle";

export type StateMachineContext = {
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
    hover: HoverZone;
  };
  messenger: {
    unreadCount: number;
  };
  catalog: {
    clips: string[];
    expressions: string[];
    gestures: string[];
  };
  rngSeed: number;
  brain?: { phase: BrainPhase; runningSubagents: number; runningExecJobs: number };
  input?: InputActivityContext;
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
  | { kind: "ui:pointer"; atMs: number; payload: { hover: HoverZone } }
  | { kind: "ui:idle"; atMs: number; payload: { idleMs: number } }
  | { kind: "user:voice_activity"; atMs: number; payload: VoiceActivityState }
  | { kind: "user:typing_activity"; atMs: number; payload: TypingActivityState }
  | { kind: "messenger:unread"; atMs: number; payload: { unreadCount: number } }
  | { kind: "timer:tick"; atMs: number; payload: { dtMs: number } };
```

Brain activity is separate from the workspace lead. `working` means the Brain
itself is thinking, calling a tool, or streaming, and takes precedence over
child and exec counts. When its own turn stops, running children select
`waiting_subagent`, otherwise running exec jobs select `bg_job`, otherwise
`idle`. Closing or losing the Brain resets it to idle. `brain:phase` fires
only when the phase changes; count changes remain available in `ctx.brain`.
For Brain-priority phone choreography, check `ctx.brain?.phase` before laptop
reactions: use phone_hold then phone_browse/phone_typing while working, and
phone_putdown then return to the laptop for the other phases. Clip names
must exist in the pack catalog. The reference script returns null for this
event so packs can supply their own choreography.
