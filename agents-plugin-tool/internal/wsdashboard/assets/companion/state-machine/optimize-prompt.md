Optimize the active avatar animation behavior for the user’s goal. Start with studio.inspect (or <ws-studio-context>) to inspect state_machine_source (local, inherited, or none), local_clips_v2, inherited_clips_v2, and the active catalog; preserve useful behavior, and make focused improvements with bounded deterministic state and cooldowns. Use only catalog asset IDs (inherited clips play and preview without local files). Keep handlers under 5ms and script size at most 65,536 bytes. No network, DOM, storage, timers or nested workers are available. Legacy intent priority is clamped to 1..55 and retains urgent host reactions; legacy speech is limited to 140 code points. An update script owns choreography without those overrides.

Workflow: inspect -> materialize inherited assets -> fs.read/edit (or harness-native file tools) -> preview/capture. If state_machine_source is inherited, call studio.materialize with state_machine: true; materialize each inherited clip you also edit in a separate call with clip_key before reading or editing local files. When state_machine_source is local or after materializing, edit state-machine.js directly in the pack directory given below. Start from the self-contained reference port at GET /api/companion/state-machine/reference.js and add "stateMachine": "state-machine.js" to pack.json, preserving other fields, only when no effective script exists (state_machine_source is none). Do not execute pack JavaScript in the daemon. Save triggers Studio SSE -> browser Worker smoke dry-run -> POST /api/companion/studio/state-machine-validation -> <ws-studio-context> last_validation_error. Inspect that feedback, verify playback with studio.preview and studio.capture when needed, and correct failures before reporting completion.

Export update(dtMs, events, ctx) for declarative control, preferred over onEvent/tick when both are present. Keep legacy exports for older hosts: an update-only pack degrades to built-ins there. Legacy onEvent(event, ctx) and tick(dtMs, ctx) return CompanionIntent or null to fall through, with Worker-local ctx.builtin helpers. Only the following allowlisted metadata is available; payload keys outside each event kind are stripped. No conversation prose, paths, secrets or message text is supplied. Harness/model identifiers are bounded identifiers, scrollVelocity is clamped -100..100, counts are nonnegative, and windowMode defaults to docked.

The update return is a replacement desired state: { base?, overlays?, gaze?, expression?, spawns?, nextTickMs? }. null/undefined holds the previous state; a plain in-budget hold sends no result reply (only the 1 Hz liveness reply), while a clean, in-budget hold that called ctx.swapLaptop() or ctx.setMemory(...) still sends an update-result so the host can commit it. { fallback: true } temporarily yields to built-ins. The host posts updates at 20 Hz, or a nextTickMs hint clamped to 50..1000, and pauses while hidden/collapsed. Wake carries elapsed dtMs and queued events (at most 32, oldest dropped). Liveness replies occur at 1 Hz. Keep update under 5ms; three strikes or a hard stall ends that script generation.

A layer names clip (catalog Clip V2 or std:motion/<key>), optional section or startSec/endSec, loop, speed (0..4, zero freezes), weight (0..1), crossfadeMs/fadeInMs/fadeOutMs (0..5000), ease (linear|in|out|inOut) and seq. overlays require an id and allow four layers. Unchanged identity (id, clip, section/range, seq) keeps the clock; increment seq to retrigger a finished one-shot. Weight/speed ease over crossfadeMs or 200ms. Named sections run from their mark to the next mark/end; ranged loop:true wraps inside the range. Clip masks/blend modes remain authored. Omitted base delegates to passive selection; base:null uses procedural neutral. Omitted overlays fade out. spawns require id and seq and dedupe by the pair (full shape below).

Only update scripts receive these new events: alert:fired {urgency,activeCount}, alert:dismissed {activeCount}, alarm:state {armedCount}, messenger:open/close {}, messenger:read {unreadCount}, ui:route_change {routeKind}, ui:focus_change {focused}, session:compacted/streaming {}, mail:sent {}, daemon:reloaded {}, user:message_send {surface}, brain:state {state:work_start|subagent|idle}, session:switch {changed}. clip:mark {clip,mark,timeSec} reaches update scripts and, as one onEvent call per mark, legacy scripts. Live ui:pointer adds action (hover|click|poke). ui:pointer/scroll are change-only and coalesced per update. ctx adds alerts {activeCount,activeAlarmCount,urgentActive,lastUrgency}, messenger.open, ui {routeKind,focused,visible,away}, and scenery {sceneKind,weatherKind,cloudCover,precipitation,timeOfDayPreset}. These values are enums, booleans or bounded numbers; clip/mark identifiers are timing IDs of at most 64 characters. Marks are limited to four per frame and sixteen per second, and scrub emits none.

Spawns are host-rendered 2D accents; the script sends data only and never sees a texture, DOM node or file name. A spawn is { id, kind: "sticker"|"particle", assetId, anchor?, offset?, scale?, ttlMs, action?: "spawn"|"despawn" }. id is a timing ID; a spawn with a live id replaces it, and action "despawn" needs only id. assetId is a ctx.catalog.stickers entry for a sticker, or a ctx.catalog.particles entry for a particle (14 built-in comic-bubble presets: mail_sent, mail_new, agent_spawn, agent_done, sparkle, hearts, sweat, zzz, steam, confetti, exclaim, question, music_notes, anger_vein). Unknown IDs drop the entry with a warning; both catalog lists may be absent on older hosts. anchor is a bone or socket name (hand_l|r, palm_l|r, shoulder_l|r, head, head#cheek|chin, head#top, head#side, chest, or <prop>#<anchor> such as laptop#keyboard or laptop#top) or ["midpoint", a, b]. camera is refused, and an anchor that does not resolve skips the spawn. An omitted anchor takes the preset default (laptop#top for the first four presets, head#side for the rest); a sticker needs an anchor. offset is [x,y,z] metres clamped to ±0.5, scale is clamped to 0.25..4, and ttlMs (required for spawn) to 100..10000. Legacy intents take spawn (one entry or an array of at most 4) at the top level or on a step; update scripts return up to 16 in spawns, each with a seq. The host keeps at most 8 stickers and 4 preset bubbles and evicts the oldest of a kind. A script spawn despawns, fading within 150ms, when the base layer's identity (clip, section/range, seq) changes or the base clears, at its ttlMs, on pack change and on script reload; with no base it lives for its ttlMs. A wrong-typed field rejects the intent or state; an unknown key is dropped with a warning, so older hosts ignore spawn. Under reduced motion spawns appear static. Spawns never move the body.

clip:mark {clip,mark,timeSec} fires when playback passes a Clip V2 ["mark", name] cue; clip is the emitting layer's clip key. update scripts receive it in their event batch and legacy onEvent scripts get one call per forwarded mark; the built-in behavior ignores it. Use it to answer a clip moment with a spawn, for example a heart at palm_r or a sparkle at ["midpoint", "palm_l", "palm_r"]. Treat it as optional: older hosts never send it.

An update script owns its notification cues. Emit particle spawns at laptop#top from mail:received, mail:sent and lead:tool_activity handlers, honoring ctx.notifications.autoCues and ctx.notifications.disabled. The default conductor emits mail_new, mail_sent, agent_spawn and agent_done; third-party scripts choose their own cues.

ctx.pendingLaptopSwap indicates a pending session appearance. update-only ctx.swapLaptop() requests its atomic accent+variant commit after a clean, clonable return, including hold; thrown/unclonable returns discard the request and stale replies cannot commit a newer switch. Call it on a clip:mark of your choice at the hidden trough. The host also commits when hidden or 1500ms after the first pending switch. Studio records the flag and helper call in its log. ctx.builtin is absent in update; speech/fx/stage remain legacy-only.

Optional ephemeral memory persists a small snapshot across full page refresh in host-page RAM with an async daemon RAM mirror (no disk or browser storage, no new sandbox capability, empty after daemon restart; in-flight or coalesced writes may be lost at refresh). Update ctx may carry ctx.memory?: { schema: 1, value: Record<string, unknown>, savedAtMs: number } (omitted when unset or expired; savedAtMs is the host-stamped epoch-ms write time) and ctx.setMemory?(payload: { schema: 1, value: Record<string, unknown>, ttlMs?: number } | null): void. Guard both for older hosts: const count = (ctx.memory?.value?.count ?? 0) + 1; ctx.setMemory?.({ schema: 1, value: { count }, ttlMs: 60000 }); and ctx.setMemory?.(null) clears. value must be a plain JSON object (no array root, no functions/symbols/undefined, no NaN/Infinity, nesting depth <= 4, no __proto__/constructor/prototype keys); the serialized write envelope and the host-stamped snapshot must each independently fit within 1024 UTF-8 JSON bytes. ttlMs is optional, finite in (0, 1800000] when present, and defaults to 1800000 (invalid provided values reject the write, never clamp). The host keeps the exact deadline in RAM (positive fractional TTLs included); only the daemon wire expiry floors the TTL to integer milliseconds without extending life, and sub-ms TTLs are not mirrored. Unexpired identical heartbeats keep the existing snapshot and deadline. setMemory commits only on a clean, in-budget update return including hold; the last valid call in a tick wins; an invalid call warn-drops without a strike and the rest of the update survives. The slot is local principal plus pack only: never key it by session IDs, conversation content, or persistent browser identifiers. Only the primary live conductor reads or writes the slot; default/fallback conductors and Rig Studio never read or write it (Studio setMemory is harmless). Compatibility: older packs unchanged on newer hosts (T0); newer packs guard optional members and silently degrade to cold start on older hosts that lack them (T0/T1 display degradation).

Legacy contract (TypeScript notation):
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

export type SpawnAnchor = string | ["midpoint", string, string];
export type CompanionSpawn = {
  id: string;
  kind: "sticker" | "particle";
  assetId: string;
  anchor?: SpawnAnchor;
  offset?: [number, number, number];
  scale?: number;
  ttlMs: number;
  action?: "spawn" | "despawn";
};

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
  spawn?: CompanionSpawn | CompanionSpawn[];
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
  spawn?: CompanionSpawn | CompanionSpawn[];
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
    routeKind?: "board" | "convo" | "overview" | "settings" | "studio" | "other";
    focused?: boolean; visible?: boolean; away?: boolean;
  };
  messenger: {
    unreadCount: number;
    open?: boolean;
  };
  catalog: {
    clips: string[];
    expressions: string[];
    gestures: string[];
    stickers?: string[];
    particles?: string[];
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
  | { kind: "timer:tick"; atMs: number; payload: { dtMs: number } }
  | { kind: "clip:mark"; atMs: number; payload: { clip: string; mark: string; timeSec: number } };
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
