---
title: "컴패니언 Unreal AnimGraph/Montage 통합 아키텍처 — 호스트 단일 권한 · 20Hz 선언형 믹서 · 레이어·크로스페이드·구간 재생"
related:
  261206-feat-companion-clip-mark-animnotify-spawn: "sibling: its `clip:mark` event and `CompanionSpawn` entry shape feed this ticket's layered marks and `spawns[]` pass-through; neither ticket blocks the other"
  261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1: "sequencing only: Phase 3 edits the Rig Studio workspace and stage after Wave 1's Selection SoT lands; not a schema blocker"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e40734ce2de027ce
sage-review-completeness-reviewed: e40734ce2de027ce
completed: 2026-12-06
---

# Companion Unreal-style AnimGraph/Montage architecture: single host authority, 20 Hz declarative mixer, layers, crossfades, and section playback

## Background

The companion's pack state machine (SM) can only ask for timed beats today,
and the host keeps several behavior paths of its own that override or bypass
the script. The VRM player also plays one clip at a time. The owner wants the
Unreal split: the host is a pure mixer and evaluator (AnimGraph), and the pack
script is a declarative conductor (Montage/state logic) that names the layers
it wants, each with its own fades and sub-range.

Verified current state (worktree at `14379319a`). Bare `*.js` citations are
under `agents-plugin-tool/internal/wsdashboard/assets/`, `companion-*/` under
`agents-plugin-tool/frontend/src/lib/`, and `*.go` under
`agents-plugin-tool/internal/wsdashboard/`.

- **One clip root.** `createPlayer` holds one `active` and one `outgoing` slot
  (`companion-clip-v2/player.ts:54-57`);
  `play()` releases the active slot into `outgoing` and starts the new clip
  (`:94-108`), and the crossfade length is the clip's own `info.fade`
  (`envelope`, `:46-52`, linear). The two slots share a 32 expanded-instance
  budget (`:101-102`). The mixer already blends several masked `FrameSource`s
  with `mode: "add"` (`mixer.ts:77-97,250`; masks from
  `playback.ts:104-106`). The dashboard runtime builds one player
  per pack (`dashboard-companion-clip-v2.js:116-122`) and `sync()` picks one
  entry from the action and sentinel and plays it (`:125-168`); the avatar
  passes `S.activeGesture` and the co-lead `activeSentinelKey` as that single
  selection (`dashboard-companion-vrm-avatar.js:560-565`) and hands the
  procedural targets to the clip rig as `S.clipBase` (`:644-649`).
  `createClipRig` evaluates one frame against `base()`
  (`dashboard-companion-vrm-clip-rig.js:4,164-170`).
- **Host overrides beside the script.** Script priority is clamped to
  `1..55` (`intent.ts:40-42,170-175`; `SCRIPT_PRIORITY_MAX = 55`,
  `DIRECTED_PRIORITY = 62` in `types.ts:200-203`). Built-in scenarios above
  the band (priority 56-100, e.g. `gloom_fail` 70) play classically
  whatever the script says, and most force `expression: "oo"`
  (`dashboard-companion-builtins.js:27-147`); their kinds form
  `URGENT_CLASSIC_KINDS` (`classic-map.ts:64-66`). The stage integration
  replays the classic `fire()` for urgent kinds, for passthrough kinds, and
  for any null script intent (`dashboard-companion-state-machine.js:6-14,378-397`),
  and drops script intents during a permission wait, error, or active alert window
  (`intent.ts:49-53`, used at `dashboard-companion-state-machine.js:323-325`).
  `PASSTHROUGH_KINDS` (`mail.send`, `session.compacted`, `user.poke`,
  `user.drag`, `route.switch`, `user.typing`, `session.streaming`) never reach
  the script (`classic-map.ts:54-56`). The reflex module triggers
  `phone_pickup` / `phone_putdown` straight through `C.triggerGesture`
  (`dashboard-companion-reflex.js:63-74,86-123,189-195`). The co-lead frame
  picks its own sentinel clip (`dizzy`, `knock_startle`, `phone_hold`,
  `sleepy`, `laptop_work`, ...) from pointer and phone state
  (`dashboard-companion-vrm-colead-frame.js:360-373`).
- **SM protocol.** A script exports `onEvent(event, ctx)` and/or
  `tick(dtMs, ctx)` returning an intent (`types.ts:170-173`;
  `worker-main.ts:98-103`). Calls run one at a time with tick coalescing and
  `CALL_QUEUE_MAX = 32` (`host.ts:56,500-506`); the 250 ms ticker pauses
  while `document.hidden` and resets its clock on wake (`host.ts:623-666`). Every call gets a reply message; the watchdog
  constants are at `host.ts:23-38`.
- **Rig Studio simulator hard-swaps clips.** `createIntentPlayer` resolves
  each beat to one clip key and calls `deps.start(key)`
  (`companion-rig-studio-author/sm-stage-player.ts:104-150`); the stage
  driver opens that clip as the Studio selection, seeks to 0, plays, and
  later restores the owner's selection (`sm-stage-driver.ts#L49-L115`), wired
  through `S.selectClip(key, { fromSimulator: true })` and
  `state.selectedKey` (`workspace.ts:30-31,56-64`). The Studio preview
  evaluates one selected asset per frame (`dashboard-companion-rig-studio-preview.js:66-146`).
- **Session switch swaps the laptop procedurally (verified at `bb0e48f9e`).**
  `onSessionSwitch()` sets the target accent and laptop seed and calls
  `beginSwap()` directly, or starts the rapid-switch dizzy spell after
  `DIZZY_TRIGGER_COUNT = 4` switches within `DIZZY_WINDOW_SEC = 2.8`
  (`dashboard-companion-vrm-colead.js:346-395,409-423`;
  constants `dashboard-companion-vrm-colead-state.js:26-27`); no SM event is
  fired. The dizzy branch commits the accent at once (`colead.js:372-380`)
  and its recovery calls `beginSwap()` (`:156-161`). The swap commits
  `props.applyAccentVisuals(S.accentHex, false)` and
  `props.applyLaptopVariant(S.laptopSeed)` at the trough
  `S.swapElapsed >= S.swapOutDuration` (`:173-182`;
  `SWAP_OUT_DURATION = 0.62`, the whole swap `0.62 + 0.42 + 0.30 = 1.34 s`),
  and the co-lead frame applies a pending variant when
  `props.isLaptopHidden()` (`dashboard-companion-vrm-colead-frame.js:180-181`,
  `dashboard-companion-vrm-props.js:176-181`). `options.onClipMark` is
  forwarded to the runtime's `onMark`, but no production caller passes it
  (`dashboard-companion-vrm.js:347-348`; `playback.ts:143-163`). The
  browser test harness does pass it through `C.makeVrmRig`
  (`internal/wsdashboard/testdata/companion-clip-v2.browser.cjs:104-109`),
  which is a ready seam for `clip:mark` browser tests.

## Decisions

- **(2535) Architecture (owner, 2026-12-06, `a`, with the owner's
  return-semantics clarification).**
  - The host VRM player is the single mixer and evaluator (pose, IK, prop,
    expression blending, spring physics). While a pack's script exports
    `update`, the host applies no out-of-band behavior override: no `1..55`
    priority clamp, no built-in scenario above the band, no forced
    `expression: "oo"`, no forced phone or sentinel pose, no reflex gesture,
    no urgent-posture drop. Every such trigger becomes an event in the next
    `update` batch. Host built-ins run only when the pack has no script, the
    script failed (strikes, crash, init failure), or the script returned
    `{ fallback: true }`.
  - The script is a declarative conductor on a fixed 20 Hz (50 ms) batched
    tick: `export function update(dtMs, events, ctx) -> MixerState | undefined | null`.
  - Return semantics: `undefined` or `null` holds the previous `MixerState`
    verbatim with no Worker-to-host result message; looping layers keep
    looping, one-shot overlays finish and fade out naturally, and no host
    built-in steps in. A `MixerState` object
    `{ base?, overlays?, gaze?, expression?, spawns?, nextTickMs? }`
    replaces the desired state declaratively: a layer whose
    `(id, clip, section, seq)` is unchanged (a range counts as a section;
    see Layer identity below) keeps its playback clock and
    eases weight and speed at frame rate; a clip or section change on the
    same layer crossfades over `crossfadeMs` (or `fadeInMs` / `fadeOutMs`
    with `ease`); an overlay the new state omits fades out over its last
    `fadeOutMs`; `base: null` shows the procedural neutral pose.
    `{ fallback: true }` hands the stage to host built-ins.
  - Power: the 20 Hz tick pauses completely while `document.hidden` or the
    companion is collapsed or hidden, and on wake one `update` receives the
    elapsed `dtMs` and the events queued meanwhile. `nextTickMs` is an
    optional slow-down hint.
  - Impulse idempotency: one-shot overlay re-triggers and `spawns[]` entries
    carry a monotonic `seq`, so a state repeated across 20 Hz ticks never
    fires twice.
  - Compatibility: a legacy script exporting only `onEvent` / `tick` keeps
    working through an internal T0 adapter that presents its output as a
    single base layer with the clip's default fades.
- **Hold sends no Worker-to-host message per tick; a 1 Hz liveness reply is
  the only standing Worker-to-host traffic.** The host-to-Worker `update`
  posts at 20 Hz are fire-and-forget and are not what (2535) limits. The
  Worker replies only when `update` returns a `MixerState` or
  `{ fallback: true }`, throws, returns an unclonable value, or ran past the
  5 ms self budget (it reports its own duration, which the host counts as a
  strike), plus one `alive` reply to an update flagged `ack` once per second.
  Per (2569), an `update` that called `ctx.swapLaptop()` and returned
  cleanly also replies on a hold: a reply with only the `swapLaptop` flag
  (with its echoed pending epoch, (2564)) and no `MixerState`, so the
  previous state holds. Any other reply it
  makes carries the same flag. A throw or an unclonable return discards the
  flag. Replies of this kind happen only on a call, so the standing traffic
  is unchanged. `alive` carries the longest `update` duration since the previous `ack`.
  An `ack` with no reply within `HARD_STALL_MS` (250 ms) is a hard stall and
  ends the generation. Rejected: a reply to every tick (contradicts (2535)
  hold), and no liveness at all (a looping script would burn a core forever,
  which breaks the power rule). The per-call 50 ms timeout does not apply to
  `update`; the 5 ms self budget, 3 strikes, and the hard stall do. Strike
  reset: today only a timely, valid, within-budget result resets the count
  (`host.ts#L424-L452`); for `update` a clean result or an `alive` whose
  longest duration is within budget resets it.
- **The host owns the clock.** The host keeps the 20 Hz timer (on the
  existing `SandboxEnv` timer and visibility hooks) and builds `ctx` with
  `buildContext` per update; the Worker's neutered-global list is unchanged.
  Rejected: a Worker-side timer, which would need a captured `setTimeout`
  inside the sandbox and move the hidden/collapsed pause into the Worker.
- **Event batching.** Events queue on the host and ride the next update; at
  most `UPDATE_EVENTS_MAX = 32` per batch, the oldest dropped first and
  counted in SM diagnostics. An event arriving while a `nextTickMs` hint
  stretches the interval brings the next update forward to the next 50 ms
  boundary. `nextTickMs` clamps to `50..1000` and stays in effect while the
  script holds. The wake update after a pause passes the true elapsed
  `dtMs` (clamped like `tick`, `host.ts:582-583`); this differs on purpose
  from the legacy ticker's reset, which stays as is for legacy scripts.
- **Complete metadata-only frontend signal dump (owner question relayed by
  the lead, 2026-12-06; confirmed).** Today the script sees 15 event kinds (at `bb0e48f9e`; 14
  at `14379319a`, before `brain:phase` landed)
  and a partial `ctx` (companion-state-machine/types.ts#L94-L168), with `ui.windowMode` hardcoded to
  `"docked"` (dashboard-companion-state-machine.js#L315-L316) and no live
  producer for `ui:pointer`, `ui:scroll`, or `ui:window_mode`. Phase 1 adds:
  - `ctx.alerts { activeCount, activeAlarmCount, urgentActive, lastUrgency }`
    and events `alert:fired { urgency: normal | alarm, activeCount }`,
    `alert:dismissed { activeCount }`, `alarm:state { armedCount }`, from the
    dashboard alert stream and notification layer (dashboard-stream.js#L911, dashboard-stream.js#L952-L963, dashboard-notifications.js#L207-L232).
  - `ctx.messenger { open, unreadCount }` and events `messenger:open`,
    `messenger:close`, `messenger:read` beside `messenger:unread` (open/close callbacks: dashboard-companion-messenger-control.js#L618-L654; unread/read: dashboard-companion-stage-signals.js#L301-L305, dashboard-companion-stage-signals.js#L351-L387). Stage click handlers at dashboard-companion-stage.js#L135-L150 initiate toggles; they are not the open/close source.
  - `ctx.ui` with the real `windowMode`, `routeKind ∈ board | convo |
    overview | settings | studio | other`, `focused`, `visible`, `away`,
    `scrollVelocity`, and the `hover` zone enum (`none | stage | rail | composer | whiteboard`, companion-state-machine/types.ts#L11-L19); events `ui:route_change`,
    `ui:focus_change`, and live producers for `ui:pointer` (hover zone
    changes and character or stage click/poke), `ui:scroll`, and
    `ui:window_mode`. Existing relay routes are `session | tracker | home`,
    not this new enum (dashboard-companion-relay.js#L605-L607).
    Board/convo are pane tabs (dashboard-convo-glue.js#L108);
    overview is a shell action (shell.js#L66), settings has a
    pathname recognizer (shell.js#L259-L270), and Studio has its
    own route (`companion_rig_studio.go#L21-L24`); see Signal
    normalization. Relay visibility and right-column focus hooks:
    dashboard-companion-relay.js#L802-L815; away state:
    dashboard-companion-focus.js#L80-L123.
  - Previously unmapped lifecycle signals as events: `session:compacted`,
    `session:streaming`, `mail:sent`, `daemon:reloaded`; the reflex
    triggers as `user:message_send { surface }` and `brain:state { state }`
    with `state ∈ work_start | subagent | idle`. `user.typing` stays covered
    by `user:typing_activity`. `session:switch` joins them per (2563).
    Existing mail/compaction and streaming edges
    are in dashboard-companion-relay.js#L556-L573;
    daemon restart detection compares boot IDs in dashboard-stream.js#L732-L742
    and reaches the assets handler at dashboard-stream.js#L1170-L1176.
  - `ctx.scenery { sceneKind, weatherKind, cloudCover, precipitation,
    timeOfDayPreset }` from the stage window's scenery state
    (scene/time preset: dashboard-companion-stage-window.js#L134-L173;
    weather subscription: dashboard-companion-stage-window.js#L27-L34).
    Weather values come from `WsWeatherFeed`: raw `weather`, `cloudCover`,
    `precipitation` become adapted `weather`, `coverage`, `precipIntensity`
    (dashboard-weather-feed.js#L18-L25), not an existing `weatherKind` field.
  - Privacy boundary: every new field and payload is an enum, a bounded
    number, or a boolean on the `dto.ts` allowlist (`dto.ts:1-7`, sanitizer
    `dto.ts:258-285`). No prose, prompt, user or agent message text, alert
    title, topic, or message string, file content, or opaque token crosses
    into the Worker; unit tests pin the allowlist. The one exception is
    `clip:mark` (2564): its `clip` and `mark` are pack-authored identifiers,
    the same kind of value as the `ctx.catalog.clips` keys the script
    already sees. They are admitted only as timing-ID shaped strings of at
    most 64 characters per the sibling's field checks, and a mark failing
    the check is not forwarded.
  - Each kind gets `EVENT_PAYLOAD_KEYS` and field checks in `types.ts` /
    `dto.ts`.
- **Delivery and rate of the new signals.** New `ctx` members are built by
  the one `buildContext` and visible to every script (additive, T0); the
  real `windowMode` replaces the hardcoded value for legacy scripts too, as
  a fix. Newly added event kinds, and events from the newly live producers,
  reach only `update` scripts, so a legacy script's event stream is
  unchanged. Producers emit on change only: `ui:pointer` on a hover-zone
  change or a click/poke, `ui:scroll` when the velocity bucket changes, and
  within one update batch only the latest `ui:pointer` hover change and the
  latest `ui:scroll` are kept. Rejected: sending the new streams to legacy
  scripts, whose default branches could start answering events they never
  saw, at one IPC call per event.
- **No `user:poke` / `user:drag` events.** No live stage emits `user.poke`
  or `user.drag`: a search of `dashboard-companion*.js` finds them only in
  the built-in declarations (`dashboard-companion-builtins.js:39,49`), and
  the stage always calls `S.runner.tick(S.now, false)`
  (dashboard-companion-stage.js#L736;
  classic drag would end through `tick(now, dragging)`,
  dashboard-companion-scenarios.js#L140-L157).
  Character clicks reach the script as `ui:pointer`. Rejected: declaring
  event kinds with no producer.
- **Remaining host reactions under `update`.**
  - Knock (`knockBody`, `dashboard-companion-stage-signals.js:230-261`): the
    FX ring, label, and `POST /api/companion/knock` stay (UI feedback and
    daemon signal, not animation authority); `S.rig.triggerKnock`'s
    `knock_startle` sentinel is a co-lead sentinel choice, so it yields to a
    declared script `base` and shows only when `base` is omitted.
  - The `bleed` breakout on `ask.open` / `session.error` (`:504-507`) stays,
    a co-lead procedural layer per Constraints.
  - Reflex: "no lease timers" covers only the client reflex lease
    (`armReflexLease`); the Puppeteer hold and its `phone_putdown`
    (`dashboard-companion-reflex.js:99-111,141-152`) belong to directed
    commands and stay.
  - `route.switch` (relay `session | tracker | home`,
    `dashboard-companion-stage.js:595`) is not batched for `update` scripts;
    `ui:route_change` from the normalized producer replaces it.
  - `ctx.builtin` (`worker-main.ts:117`) is not passed to `update`, since its
    legacy intents cannot be returned as `MixerState`; `{ fallback: true }`
    is how a script defers to built-ins, and `reference.js` says so.
    Rejected: a Worker-side intent-to-state translator (see Legacy adapter).
- **Signal normalization.**
  - `routeKind` precedence: the Studio page (its own route,
    `companion_rig_studio.go:21-24`) → `studio`; the settings pathname
    (`shell.js:259-270`) → `settings`; the overview shell view → `overview`;
    otherwise the active pane tab `board` or `convo`; anything else
    (relay `tracker` / `home`, unknown) → `other`.
  - `focused` is window focus (`document.hasFocus()` plus `focus`/`blur`);
    `away` is the existing away state (`dashboard-companion-focus.js:80-123`);
    `visible` is `!document.hidden`. Right-column focus is not exposed.
  - `alarm:state { armedCount }`: the stream carries only an alarm revision
    (`dashboard-stream.js:960-963`); `armedCount` is the armed-alarm count
    of the list the notification layer already reloads on that wake
    (`dashboard-notifications.js:207-232`), emitted after the reload. No new
    request is added.
  - Scenery uses the adapted `WsWeatherFeed` values: `weatherKind` is the
    adapted `weather` enum, with `unknown` for anything outside it;
    `cloudCover` is adapted `coverage` and `precipitation` is
    `precipIntensity`, both `0..1`; `sceneKind` and `timeOfDayPreset` are
    the stage window's built-in scene and time-preset enums, with `unknown`
    for anything else, so a pack-provided scene ID (shader-pack decision
    `(2479)`) never crosses the DTO.
- **`MixerState` shape and validation.** A new host-side validator follows
  the intent rule (`intent.ts:1-7`): a wrong type is a `Violation` (strike);
  an unusable name drops that field or entry with a warning.
  - Layer `{ clip, section?, startSec?, endSec?, loop?, speed?, weight?,
    crossfadeMs?, fadeInMs?, fadeOutMs?, ease?, seq? }`; an overlay adds a
    required timing-ID `id`. `base` is one layer or `null`; `overlays` holds
    at most 4 (more is a `Violation`), drawn in array order over the base.
  - `clip` resolves like a live action (`selection()`,
    `dashboard-companion-clip-v2.js:76-98`): a pack clip-v2 key
    (`ctx.catalog.clips`; actions, then sentinels), else a std motion key (`std:motion/<key>`); a
    legacy v1 or VRMA name, or anything else, drops the layer with a warning
    in SM diagnostics. `speed` clamps to `0..4` (0 freezes), `weight` to `0..1` (default 1),
    each fade to `0..5000` ms, `seq` to a non-negative safe integer.
    `ease ∈ linear | in | out | inOut`, default `linear` (today's envelope).
    `section` and `startSec`/`endSec` are exclusive: with both, `section` is
    dropped with a warning.
  - Layer identity is `(id, clip, section or [startSec, endSec], seq)`: a
    range change is a section change and crossfades. On an unchanged
    identity, a `weight` or `speed` change eases linearly over the layer's
    `crossfadeMs` when given, else 200 ms.
  - `gaze` is a gaze ID (`gazeId`, companion-state-machine/dto.ts#L52-L55), `expression` a catalog expression ID.
  - Each layer keeps the clip's authored mask and blend mode; the layer
    weight multiplies the clip's envelope. Rejected: per-layer mask/blend
    overrides, which would add a second mixing vocabulary beside the clip
    document's.
- **Omitted fields.** An omitted `base` means the script leaves the base to
  the host's passive layer (today's sentinel and gesture selection), which
  is an opt-in delegation, not an override; `base: null` is the procedural
  neutral pose with no clip. Omitted `gaze` / `expression` likewise fall to
  the host's passive values. Rejected: omitted means "keep the previous
  base", which would make a declarative state depend on history.
- **`{ fallback: true }` is reversible.** It routes later triggers to the
  classic runner (built-ins) while the script keeps receiving updates; the
  next `MixerState` takes the stage back. Strike, crash, and init fallbacks
  keep today's per-revision memory (`host.ts:34-38`).
- **Sections.** A named `section` runs from the tick of the clip mark with
  that name to the next mark in tick order, or to the clip end. `startSec` /
  `endSec` clamp into the clip duration. A ranged layer plays its timeline
  linearly and ignores the clip's authored loop; `loop: true` wraps within
  the range. A section that does not resolve against the compiled marks
  plays the whole clip and logs a diagnostic. When several marks share a
  name, the first in tick order starts the section. A range that is empty
  after clamping (`startSec >= endSec`) is ignored with a diagnostic and the
  whole clip plays. Rejected: `name.start` /
  `name.end` mark pairs, which double the markers an author places for the
  common back-to-back sections.
- **Spawns.** `spawns[]` entries use the `CompanionSpawn` shape settled in
  `261206-feat-companion-clip-mark-animnotify-spawn` plus a required `seq`;
  an entry fires once per `(id, seq)` and is handed to that ticket's spawn
  seam. Until that seam exists, entries are validated for `id` and `seq`
  only and logged in SM diagnostics.
- **Legacy adapter on the host side.** A legacy script and the built-in
  path keep today's classic runner arbitration (clamp, urgent replay,
  directed beats, speech). The adapter converts the runner's playing beat
  into a `MixerState` with the beat's expression and gaze and the clip's
  default fades. The live resolver keeps today's live selection: the beat's
  clip or gesture goes through the `selection()` action lookup
  (`dashboard-companion-clip-v2.js:76-98`) and becomes the one base layer;
  otherwise `base` is omitted, so the passive sentinel, procedural poses
  (`stand` stays `computeStandTargets` / co-lead) and procedural gestures
  (`vrmGestures`) apply as today, keeping desk reach and the rail-alert desk
  lock (`!steppedClip`, `vrm-avatar.js:608`). The `clipNames` std fallbacks
  and aliases (`sm-stage-player.ts:72-83`) form a separate Studio resolver
  injected only in Rig Studio. Rejected: wrapping legacy scripts inside the
  Worker, which would re-implement the runner's priority, cooldown, urgent,
  and directed rules and drift from them.
- **VRMA stays an exclusive path.** Legacy `kind: "vrma"` entries (pack
  `animations`, routed by `sync()` to the THREE AnimationMixer,
  `dashboard-companion-clip-v2.js:142-145`, `vrm-avatar.js:562-575`) are not
  `FrameSource`s and stay outside the layered mixer. While a VRMA entry
  plays, the layered mixer is suspended (layers keep their desired state,
  clocks frozen) and a diagnostic is logged once per entry; it resumes when
  VRMA ends. `MixerState` cannot name VRMA. Rejected: converting VRMA to
  clip sources (a format port).
- **(2563) Session-switch laptop swap under `update` (owner, 2026-12-06,
  `a`: a T0 surgical addendum to this ticket, within the max-T1 cosmetic
  policy).** Rejected: `b`, deferring both gaps to a separate follow-up
  ticket. The addendum closes two gaps found while authoring a clip-driven
  `laptop_swap.clip2.json` under the single-authority `update` protocol.
  - Trigger event: `session:switch` is added to the `StateMachineEvent`
    union, `EVENT_PAYLOAD_KEYS`, the field checks, and the `update` event
    contract; like the other new kinds it reaches only `update` scripts.
    While the `update` path is active, `onSessionSwitch()` does not start
    the procedural `beginSwap()` / `evalSwapBeat()` dive: it records the
    pending `{ targetAccentHex, laptopSeed }` on the host, keeps the
    current laptop appearance visible, and enqueues `session:switch` for
    the next 20 Hz update. It skips the whole procedural tail of
    `onSessionSwitch()` (`colead.js:369-394`): the dizzy trigger, and the
    `swapBlocked()` branch's `parkSwap()`. Without that, a parked
    `S.swapDeferred` would later reach `beginSwap()` at `:166-168` and
    would block the hidden-laptop check at `colead-frame.js:181`. Legacy
    (non-`update`) packs keep today's procedural `beginSwap()` /
    `evalSwapBeat()` path unchanged.
  - Entering the `update` path (pack activation, or a `MixerState` after
    `{ fallback: true }`) cancels any in-flight or parked procedural swap
    (clearing `S.swapActive` and `S.swapDeferred`). Its not-yet-applied
    target becomes the pending appearance, with a fresh deadline. A dizzy
    spell already running plays out, so the body does not snap. On the
    `update` path, though, neither its sway-to-recover accent commit
    (`colead.js:146-149`) nor its recovery `beginSwap()` (`:156-161`) runs,
    so the accent and the laptop variant change only together through the
    pending-appearance commit.
  - Commit seam: superseded by (2564) below. The owner's first draft, a
    host intercept of a reserved `["mark", "swap_laptop"]` clip mark, is
    rejected there.
  - Safe fallback: so a pack that ignores `session:switch`, plays no swap
    clip, or never calls `ctx.swapLaptop()` never keeps stale stickers or
    accent, a pending appearance also commits as soon as
    `props.isLaptopHidden()` is true, or once `1500 ms` have passed since the
    `onSessionSwitch()` that set it (just above the `1.34 s` procedural
    swap). Both checks run in the existing co-lead frame step, so no new
    timer or frame loop is added (performance constraint). Every commit path
    is idempotent: the first commit clears the pending state, and a later
    one is a no-op.
- **(2564) Explicit `ctx.swapLaptop()` with generic `clip:mark` (owner,
  2026-12-06, `a`).** The host learns no mark name. Clips belong to the
  pack, so the pack picks its own AnimNotify mark name (for example one
  authored at the hidden under-desk trough, about `t = 0.62 s` in
  `laptop_swap.clip2.json`). It reacts to that mark's `clip:mark` event by
  calling a host helper.
  - Generic marks: every clip mark fired during live playback, from the
    base or any overlay layer, is queued as a `clip:mark` event for the next
    `update`. The host does no string matching on mark names. The shape and
    bounds are those settled in
    `261206-feat-companion-clip-mark-animnotify-spawn`:
    `{ clip, mark, timeSec }`, its field checks, at most 4 per frame and 16
    per second per stage, with the excess dropped and counted. Scrub never
    fires marks.
  - `ctx.pendingLaptopSwap: boolean` (built by `buildContext`) is true while
    a session-switch appearance is pending. `ctx.swapLaptop(): void` exists
    only on the `update` context.
  - Tick-deferred commit: calling `ctx.swapLaptop()` only flags the
    request. If `update` returns cleanly (no throw, and a clonable value),
    the host commits the pending appearance through
    `props.applyAccentVisuals()` and `props.applyLaptopVariant()` and clears
    `pendingLaptopSwap`. Otherwise the request is discarded and nothing is
    committed. Each pending appearance gets a host-side monotonic epoch. The
    update message carries the epoch current at post time in its envelope
    (not in the script-visible `ctx`), and the Worker echoes it beside the
    `swapLaptop` flag. The host decides at reply time: it commits only when
    the echoed epoch equals the current pending epoch. A stale flag (the
    fallback already committed it, or a newer switch replaced it), repeated
    calls in one update, and calls while nothing is pending are no-ops.
  - Rig Studio simulator parity (Phase 3): the simulator context also
    provides `ctx.pendingLaptopSwap` and `ctx.swapLaptop()`. A simulated
    `session:switch` sets the pending flag; a call clears it and is
    recorded in the simulator log.
  - Rejected: a host-intercepted magic mark string (`swap_laptop`), which
    puts a pack's clip vocabulary into the host and breaks the
    single-source-of-truth split; and an imperative `seq`-style
    `MixerState` field (for example `laptopSwapSeq`), which adds
    idempotency boilerplate to every pack for a one-shot host effect.
- **Session-switch details (lead digest, 2026-12-06, confirmed).**
  - (2565) The `session:switch` payload is `{ changed: boolean }`, with
    `EVENT_PAYLOAD_KEYS["session:switch"] = ["changed"]`. `changed` is true
    when the switch made a new appearance pending, meaning the accent or the
    laptop seed differs from the visible one. The host enqueues only on an
    actual switch: the same ID and the initial sync return early
    (`colead.js:346-358`). Rejected: `{ sessionId, changed }`. The privacy
    boundary bars opaque tokens from new payloads, the script already reads
    `ctx.lead.sessionId`, and a "session changed" flag would always be true.
  - (2566) On the `update` path, `onSessionSwitch()` also skips the
    rapid-switch dizzy trigger and its immediate accent commit
    (`colead.js:372-387`). A pack can count `session:switch` events by
    `atMs` and play its own dizzy clip. Rejected: keeping the dizzy spell as
    a co-lead procedural beat. It commits the accent at once and its
    recovery calls `beginSwap()` (`:156-161`), which contradicts (2563) and
    (2535).
  - (2567) "The `update` path is active" means an `update` script holds the
    stage. After `{ fallback: true }` or a generation fallback,
    `onSessionSwitch()` runs the procedural swap, and an appearance still
    pending at that moment commits through the (2563) fallback. This
    follows from (2535) and the reversible-fallback decision.
  - (2568) The `1500 ms` bound counts from the switch that first made an
    appearance pending. A later switch while one is pending replaces the
    target (new epoch) but keeps the deadline. A switch back to the
    still-visible appearance (X→Y→X before the commit) clears the pending
    state, and its event carries `changed: false`. Rejected: restarting the deadline on
    every switch, which lets rapid switching defer the commit
    indefinitely.
  - (2569) `ctx.swapLaptop()` is a Worker-local helper on the `update` view
    (like `ctx.builtin`, `worker-main.ts:117`), never cloned. Its request
    reaches the host as a `swapLaptop` reply flag, per the hold decision and
    the Sandbox boundary constraint.
  - (2570) The Rig Studio has no laptop prop (no `applyLaptopVariant` or
    `laptopSeed` in `dashboard-companion-rig-studio*.js` or
    `companion-rig-studio-author/*.ts`). Simulator parity therefore records
    the pending flag and a log entry per call, and queues `clip:mark` from
    the simulator's mixer playback (scrub stays silent). It adds no laptop
    mesh.
  - (2571) This ticket adds `clip:mark` for `update` scripts only, under the
    Delivery decision. Delivery to legacy `onEvent` scripts and spawns stay
    with `261206-feat-companion-clip-mark-animnotify-spawn`, and whichever
    ticket lands second adapts the other's seam (Sequencing constraint).
- **Obsolete code to retire.** For `update` scripts: the urgent and
  null-intent replays in `wrapRunner.fire`, the urgent-posture drop, the
  `apply()` 55 cap, the reflex gesture calls, and the procedural
  session-switch swap per (2563). In the VRM player: the
  single-root `clipRt.sync(action, sentinel)` selection, replaced by the
  layered mixer fed from the adapter or the script. In Rig Studio: the
  intent player's beat-to-`selectClip` hard swap and the stage driver's
  snapshot/select/seek/restore chain (`sm-stage-player.ts`,
  `sm-stage-driver.ts`), with their tests rewritten.

## Constraints

- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- **Implementation Conventions manuals (read before editing matching
  paths):** `ai-docs/manuals/frontend-typescript.md`,
  `ai-docs/manuals/testing.md`, `ai-docs/manuals/performance.md`,
  `ai-docs/manuals/release-compatibility.md`,
  `ai-docs/manuals/shipped-surface-boundary.md`,
  `ai-docs/manuals/companion-pet-rigging.md` (VRM companion manifests,
  Clip V2, Rig Studio; Phase 3 updates it), and
  `ai-docs/manuals/dashboard-style.md` for any dashboard asset styling.
- **Compatibility, capped at T1** (`policy.cosmetic-avatar-max-t1`, owner
  directive `(2518)`): nothing here may crash the daemon or touch core MCP,
  session, worktree, or whiteboard stores; the worst case is a held pose or
  a fallback to built-ins. Legacy `onEvent` / `tick` packs behave as today
  (T0). An `update`-only script on an older binary fails its init check
  (`worker-main.ts:98-99`) and that binary falls back to built-ins (T1); the
  shipped reference tells authors to also export `onEvent` / `tick` for
  older hosts, and a newer host prefers `update` when both exist. Add the
  scenario row to `ai-docs/manuals/release-compatibility.md`.
- **Puppeteer directed beats and the co-lead procedural layers stay.**
  `runner.direct()` (`dashboard-companion-stage-signals.js:465`) is an
  explicit agent command at `DIRECTED_PRIORITY = 62`, not a host built-in;
  (2535) does not list it and the stage header keeps it untouched
  (`dashboard-companion-state-machine.js:13-14`). While a directed beat
  plays it is shown through the adapter as the base layer over the script's
  base, and the script's overlays continue. Co-lead procedural targets
  (desk keyboard reach, rail-alert desk lock, phone-arm IK, breakout) stay
  evaluator layers gated by the existing pose ownership
  (`dashboard-companion-vrm-avatar.js:604-643`); only the co-lead sentinel
  clip choice yields to a script `base`.
- **`MixerState` carries exactly the (2535) fields.** Speech, `fx`, and
  `stage` beats are not part of `update` here; a pack that needs quips keeps
  the legacy contract. A speech impulse is an additive follow-up.
- **Sandbox boundary unchanged.** No THREE, DOM, URL, or timer reaches the
  script. `ctx` stays `buildContext` output plus Worker-local helpers that
  never cross `postMessage`: `ctx.builtin` for legacy calls
  (`worker-main.ts:117`), and `ctx.swapLaptop()` for `update` calls, which
  only sets a flag reported in the reply (2569).
- **`ctx.brain` sequencing.** The owner's `ctx.brain` item (2530) has no
  ticket; it landed on `develop` as commits `6d8d8b301` ("expose Brain
  activity phases to pack state machines") and `81608c9cc` ("add ctx.brain
  3-phase activity"), which are not ancestors of this branch's base
  `14379319a` (no `brain` field in
  companion-state-machine/dto.ts#L172-L214
  there). The Phase 1 implementation branch is cut from a base that contains
  both commits and extends the same `buildContext` / `types.ts` rather than
  editing them in parallel. If the dispatch base lacks them, the worker
  stops and reports to the lead instead of adding a `brain` field itself.
- **Sequencing.** Phase 3 starts after
  `261206-feat-rig-studio-unified-selection-gizmos-and-ux-wave1` merges
  (both edit `workspace.ts` and the Studio stage). Coordinate with
  `261206-feat-companion-clip-mark-animnotify-spawn`: with layers, each
  layer reports its own clip key on marks; whichever ticket lands second
  adapts the other's seam.
- `performance.md`: the mixer allocates nothing per frame (preallocated
  layer slots and scratch arrays), the stage RAF stays the only frame loop,
  the Worker tick stops while hidden or collapsed, and an idle looping base
  with a holding script costs only the 20 Hz host-to-Worker posts (fewer
  under a `nextTickMs` hint) and the 1 Hz liveness reply.
- Shipped surface: the SM `reference.js` and `optimize-prompt.md` under
  `assets/companion/state-machine/`
  ship to agents; follow `shipped-surface-boundary.md` when documenting
  `update`, `MixerState`, and the new events.
- **Source size and line endings.** Every hand-written file stays strictly
  under 40,960 bytes and LF-only; never edit `.gitattributes`. New behavior
  goes into new modules (for example
  `companion-clip-v2/layered-mixer.ts`,
  `companion-state-machine/mixer-state.ts`,
  `companion-state-machine/update-host.ts`,
  `companion-state-machine/legacy-adapter.ts`) and new test files. Audit at
  `14379319a` (raw bytes; all 27 edit targets zero CR):

  | Edit target (under `agents-plugin-tool/`) | Bytes | Headroom | Flag |
  |---|---:|---:|---|
  | `internal/wsdashboard/assets/dashboard-companion-rig-studio-stage.js` | 40,355 | 605 | do not grow |
  | `frontend/src/lib/companion-rig-studio-author/workspace.test.ts` | 40,415 | 545 | new tests in new files |
  | `frontend/src/lib/companion-rig-studio-author/workspace.ts` | 38,299 | 2,661 | thin wiring only |
  | `internal/wsdashboard/assets/dashboard-companion-vrm-avatar.js` | 35,139 | 5,821 | move logic out |
  | `internal/wsdashboard/assets/dashboard-companion-stage-signals.js` | 35,003 | 5,957 | move logic out |

  Every other edit target (SM `host.ts`, `dto.ts`, `types.ts`, `intent.ts`,
  `worker-main.ts`, their tests; Clip V2 `mixer.ts`, `playback.ts`,
  `player.ts`; `dashboard-companion-state-machine.js`, `-clip-v2.js`,
  `-reflex.js`, `-builtins.js`, `-vrm-clip-rig.js`, `-rig-studio-preview.js`,
  `-rig-studio-timeline.js`; `sm-stage-player.ts`, `sm-stage-driver.ts`,
  `sm-presets.ts`; `reference.js`, `optimize-prompt.md`; the rigging manual)
  had at least 7,700 bytes of headroom.

  The (2563) targets, measured at `bb0e48f9e` (zero CR):

  | Edit target (under `agents-plugin-tool/internal/wsdashboard/assets/`) | Bytes | Headroom | Flag |
  |---|---:|---:|---|
  | `dashboard-companion-vrm.js` | 39,202 | 1,758 | forwarding only; mark queuing lives elsewhere |
  | `dashboard-companion-vrm-colead.js` | 31,062 | 9,898 | pending state and commit |
  | `dashboard-companion-vrm-colead-frame.js` | 20,994 | 19,966 | fallback check |

## Prior Decisions

- 046e3087f (2026-12-06, commit): "Final hygiene found the preexisting workspace.test.ts exceeded the user-required strict 40960 byte limit." — bearing: constrains
- 0e5df67c8 (2026-12-03, commit): "stageAnchors() in stage-plan.ts is shared by planStages and mixer handoffLookup" — bearing: constrains
- be783760f (2026-12-03, commit): "M-3: kept rig-studio-preview spring settling unchanged; only the mixer comment was corrected" — bearing: constrains
- 3b516895e (2026-12-01, commit): "Keep model-dependent anchors and VRM operations on the host boundary so both surfaces share timing, transitions, blending and dependency ordering." — bearing: supports
- 261129-research-companion-puppeteer-control-sheet (2026-11-29, Confirmed Decisions): "Stage 2 adds bone-mask and Three.js additive/masked multi-layer mixer blending." — bearing: supports
- 261122-feat-ws-companion-shell-engine (2026-11-22, Decisions): "Pair with the always-on passive gaze priority stack." — bearing: contradiction candidate, resolved by the Omitted fields decision: the passive gaze stack stays the default, and a script's `gaze` replaces it only while the script names one.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | SM, Clip V2, Studio, dashboard assets and manuals |
| scope.surface | cross-module | Script/Worker/host protocol and live/Studio rendering |
| scope.new_public_symbol | yes | update script export and new script events |
| scope.new_type_contract | yes | MixerState, layers, update signature and ack/alive protocol |
| scope.test_surface | new-files | Phases 1–2 require new validator, Worker, loop, mixer and adapter tests |
| complexity.reuse_points | confirmed | Read createPlayer, buildContext, sanitizeEvent, clipNames and StageDriver |
| complexity.side_effect_risk | high | Replaces live arbitration and playback alongside directed/procedural ownership |
| risk.correctness | high | Clock identity, range wraps, fades, event ordering and legacy parity interact |
| risk.fit | high | Host authority must coexist with passive delegation and procedural layers |
| risk.test | high | Worker silence/liveness, visibility transitions and WebGL parity span runtimes |
| risk.security_or_contract | moderate | New DTO/Worker contracts must preserve sandbox redaction and older-host fallback |

## Phases

### Phase 1: Single host authority and the 20 Hz `update` protocol

Goal: a pack script exporting `update` drives the live companion through
batched 20 Hz updates with no host override and sees every frontend signal
as metadata; holding sends no Worker-to-host message per tick; legacy
scripts are unaffected.

- `types.ts` / `dto.ts`: `MixerState` and layer types,
  `UPDATE_INTERVAL_MS = 50`, `UPDATE_EVENTS_MAX = 32`, the new event kinds
  and `ctx` members with payload keys and field checks; `mixer-state.ts`
  holds the validator.
- Signal producers (the signal-dump decision): wire alerts and alarms,
  messenger open/close/read, route, focus, visibility and away, live pointer,
  scroll and window mode, the lifecycle kinds, and scenery
  metadata into the stage integration's event queue and `ctx` source, each
  reduced to its enum, count, or boolean at the producer so no text leaves
  it. Prefer one small new classic module for the producers over growing
  `dashboard-companion-stage-signals.js`.
- `worker-main.ts`: detect an `update` export (preferred over `onEvent` /
  `tick` when both exist), report the contract in `ready`, run
  `update(dtMs, events, ctx)` timed and cloned like today's calls, and reply
  only per the hold decision (result, fallback, error, protocol error, over
  budget, `alive` on `ack`).
- `host.ts` (or a new `update-host.ts`): the 20 Hz update loop with
  fire-and-forget posts, event queue and cap, `nextTickMs`, the
  hidden/collapsed pause with the elapsed-`dtMs` wake flush, the 1 Hz `ack`
  and hard-stall check, strikes from Worker-reported durations, and the
  reversible `{ fallback: true }`. The collapsed/hidden signal comes from
  `railDocked`, `S.vrmRailVisible` and `S.characterHidden` (dashboard-companion-stage-layout.js#L89-L105, dashboard-companion-stage-layout.js#L229-L241); the SM currently watches only document visibility and needs stage notification wiring (companion-state-machine/host.ts#L155-L163).
- `dashboard-companion-state-machine.js`: for an `update` script, every
  fired kind except `route.switch` goes to the batch (translated or newly
  mapped) and the classic
  `fire()` is not replayed; the urgent-posture drop and the 55 cap do not
  apply; `{ fallback: true }` and generation fallback restore the classic
  path. Legacy scripts keep `wrapRunner` exactly as today.
- `dashboard-companion-reflex.js`: with an `update` script active, emit
  `user:message_send` and `brain:state` instead of calling
  `triggerGesture`, and arm no reflex lease (the Puppeteer hold stays).
- Session-switch swap ((2563), (2564)): `session:switch` and `clip:mark`
  in `types.ts` / `dto.ts`, and `ctx.pendingLaptopSwap` in `buildContext`.
  On the `update` path ((2567)), `onSessionSwitch()` records the pending
  appearance and enqueues the event instead of calling `beginSwap()` or
  starting the dizzy spell ((2565), (2566)). The live
  `onClipMark` wiring queues every mark as `clip:mark` with the sibling's
  bounds; in the interim single-root runtime that is the base clip's marks.
  `worker-main.ts` adds the Worker-local `ctx.swapLaptop()` to the `update`
  view. It reports a request, echoing the envelope's pending epoch, only
  after `update` returns cleanly; the host then commits on an epoch match.
  The co-lead frame runs the `isLaptopHidden()` / `1500 ms` fallback, with
  the deadline set by the first pending switch (2568).
  Co-lead to SM seam: the SM stage integration reaches the rig only through
  `S.rig`, and `onSessionSwitch` arrives through `rigApi`
  (`dashboard-companion-vrm.js:551-555,698-712`). Add four entry points:
  - an "`update` path active" setter, driven by the update-script status
    and the fallback state;
  - a switch callback into the SM event queue carrying `changed`;
  - pending state and epoch exposure for `buildContext` (for example via
    `getCoLeadState()`);
  - a commit-by-epoch entry point for the reply flag.

  In `dashboard-companion-vrm.js` these stay one-line `rigApi` delegations
  (1,758 bytes of headroom), with the logic in `colead.js` or a new module.
- Interim rendering until Phase 2: the desired state's base clip, expression,
  and gaze drive the existing single-root runtime (clip default fades);
  overlays, sections, and spawns are validated, held, and reported in SM
  diagnostics as not yet rendered.
- Docs: `reference.js` and `optimize-prompt.md` document `update`, the
  return semantics, the events (including `session:switch` and
  `clip:mark`), `ctx.pendingLaptopSwap` and `ctx.swapLaptop()` with the
  automatic fallback, the dual-export advice, and that `ctx.builtin` is
  absent under `update`.

Verification: new `node --test` files for the validator (each field, clamps,
the 4-overlay `Violation`, exclusive `section`/`startSec`, catalog drops),
the Worker contract (prefers `update`; no reply on hold; replies on state,
fallback, throw, over budget, `ack`), and the update loop on a fake
`SandboxEnv` (50 ms cadence, event batching and cap, `nextTickMs`, pause on
hidden and collapsed with one wake update carrying elapsed `dtMs` and queued
events, hard stall from a missing `alive`, reversible fallback). A stage
integration test proves that with an `update` script no urgent, passthrough,
or null-intent classic replay happens, the reflex emits events instead of
gestures, and a legacy script still gets today's replays and clamp. Signal
tests: `dto` cases for every new kind and `ctx` member (accept, strip
unknown keys, reject out-of-range values and non-enum strings); a privacy
test that feeds producers inputs carrying alert titles, message text, and
tokens and asserts that no string outside the enums (and the timing-ID
shaped `clip:mark` identifiers, whose malformed names are dropped) reaches the posted
payload; producer tests for change-only emission, per-batch coalescing of
`ui:pointer` / `ui:scroll`, the `routeKind` precedence, `armedCount` after
the alarm reload, the `weatherKind` `unknown` fallback, the real `windowMode`,
and that a legacy script receives none of the new event streams.
Session-switch tests ((2563), (2564)):
- (a) With an `update` pack, a switch enqueues `session:switch` and does
  not run `beginSwap()`, and the previous accent and laptop variant stay
  applied. With a new appearance, `changed` is true and
  `ctx.pendingLaptopSwap` is set. When the accent and seed match, `changed`
  is false and nothing is pending. A switch back to the visible appearance
  (X→Y→X) clears the pending state. Four switches within `2.8 s` start no
  dizzy spell. A switch while `swapBlocked()` is true parks nothing, and no
  later `beginSwap()` runs once the knock or phone beat clears. Entering
  the `update` path mid-swap cancels the procedural swap and leaves its
  target pending. Entering it mid-dizzy lets the spell finish without
  changing the accent alone and without a later `beginSwap()`.
- (b) A custom-named clip mark arrives as `clip:mark`. An `update` that
  calls `ctx.swapLaptop()` and returns cleanly, including a hold return,
  commits `applyAccentVisuals` and `applyLaptopVariant` together and clears
  the flag. One that calls it and then throws commits nothing. Repeated
  calls, or calls with nothing pending, are no-ops. A flag whose echoed
  epoch is stale, because the fallback committed A and a new switch made B
  pending before the reply arrived, does not commit B.
- (c) With no call, the pending appearance commits when `isLaptopHidden()`
  turns true, or at the `1500 ms` bound counted from the first pending
  switch: a second switch at `1000 ms` still commits its target at
  `1500 ms`. After `{ fallback: true }`, a switch runs the procedural swap
  again.
- (d) A legacy pack's switch still runs the procedural `beginSwap()` /
  `evalSwapBeat()` swap and its trough commit unchanged.
`npm --prefix agents-plugin-tool/frontend run verify` passes.

### Result (45eaaaae5) - 2026-12-06

- Completed the single-authority `update` contract, metadata DTOs and real
  signal producers, batched 20 Hz scheduling, silent holds, liveness and
  strike handling, reversible fallback, visibility pause/wake, and the
  epoch-matched laptop-swap handshake. Legacy runner/reflex behavior and
  directed priority-62 beats remain covered.
- Fixed the retry fixture by injecting its visible-laptop factory before
  co-lead evaluation; pending deadlines use the first pending switch's
  wall-clock time. The original retry checkpoint is superseded by these
  completed Results.
- Added validator, Worker, fake-clock host, privacy/producer, live attachment,
  and swap regression coverage. Final SM tests: 143 pass; final live Node
  sweep: 550 pass, zero failures or skips. Full frontend verification also
  passes (Phase 3 evidence).
- Decisions: relay through the actual
  `companion-state-machine-bridge.ts`; expose optional deterministic
  `stepUpdate` through the same controller for Studio; keep strict timing-ID
  validation and normalize standard clip IDs at producer seams.
- Updated shipped reference/optimization guidance and recorded T0 legacy /
  T1 older-host fallback compatibility without changing core stores.
- Independent exact-base review: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/ff47dfa7-01-findings.md` (CLEAN).

### Phase 2: Shared layered clip mixer (`createLayeredClipMixer`)

Depends on Phase 1's validated desired state.

- `companion-clip-v2/layered-mixer.ts`: a base slot and up to 4 overlay
  slots, each an active/outgoing pair built on the `player.ts` slot logic
  (extract the shared slot code rather than copying it), producing one
  `FrameSource[]` per frame for `createClipRig` / `mixer.ts`. Identity
  matching on `(id, clip, section or range, seq)`; weight and speed ease per
  the Layer identity rule; per-transition `crossfadeMs` or `fadeInMs`/`fadeOutMs`
  with `ease`; omitted overlays fade out and free their slot; a finished
  one-shot stays finished until its `seq` changes. The 32 expanded-instance
  budget covers all slots; when a new layer would exceed it, the last
  overlay in array order is refused with a diagnostic.
- Section and range playback: resolve `section` from the compiled marks,
  clamp `startSec`/`endSec`, play linearly with `speed`, loop within the
  range, and keep mark emission correct across a range wrap (two half-open
  segments, as `clock.ts` does for loop wraps).
- `spawns[]` pass-through with `(id, seq)` dedupe to the spawn seam.
- Live wiring: `dashboard-companion-clip-v2.js` and
  `dashboard-companion-vrm-avatar.js` feed the layered mixer from the
  script's desired state or from the legacy adapter (classic runner beat,
  directed beat, or passive sentinel selection), retiring the single-root
  `sync()` selection; `base: null` yields the procedural targets alone.
  Marks from every active layer (base and overlays) are queued as
  `clip:mark` per (2564), each reporting its own layer's clip key.
- `legacy-adapter.ts`: beat to `MixerState` with an injected clip resolver,
  shared by the live host and Studio: the live resolver per the Legacy
  adapter decision; the Studio resolver is the `clipNames` order moved out
  of `sm-stage-player.ts`.
- VRMA: entries keep the AnimationMixer path and suspend the layered mixer
  per the VRMA decision.

Verification: `node --test` files for the layered mixer (clock kept on an
unchanged identity, crossfade on clip or section change, `seq` re-trigger,
omitted-overlay fade-out, each ease, speed 0 freeze, budget refusal,
section from marks, unresolved section, range loop with marks across the
wrap, no allocation in the steady-state frame path checked by reusing the
same output array), adapter equivalence with the live resolver (a legacy
beat sequence renders the same weights over time as today's `createPlayer`
with clip-default fades; a `pose: "stand"` beat with no clip or gesture
yields no base layer, so the passive sentinel and desk reach stay), a VRMA
entry suspending and resuming the layers, spawn dedupe, and marks from base
and overlay layers queued as `clip:mark` with each layer's clip key
(2564). Existing Clip V2 tests (`engine`, `scrub-determinism`,
`ownership-runtime`, `std-sentinel`) stay green.

### Result (45eaaaae5) - 2026-12-06

- Completed shared `createLayeredClipMixer` and extracted player-slot
  evaluation: base plus four overlays, identity/seq transitions, sections and
  ranges, easing, speed/freeze, authored outro/marks, pooled frame output,
  total-instance budget priority, spawn dedupe, and VRMA suspension.
- Both live playback and Studio use the shared legacy adapter. Omitted base
  delegates passive selection; explicit null releases the base. Procedural
  desk/phone/breakout layers retain their existing pose-ownership gates,
  while explicit expression/gaze fields control their passive delegation.
- Independent review found retiring-lane reuse and duplicate-ID double
  stepping. Commit `613e8e717` removes recycled retirement membership,
  protects returning IDs, and deduplicates IDs in validator and direct
  mixer paths. Chained transitions across fifteen IDs pin unique samples
  and one clock advance per frame.
- Verification: 259 focused mixer/adapter/validator/Studio tests pass;
  existing engine, scrub, ownership and sentinel coverage passes in the
  full frontend suite. Live runtime/VRMA/swap/motion tests pass with built
  assets; Clip V2 Chromium acceptance passes (63.82 s). Shared clip bundle
  remains below 64 KiB gzip.
- No spawn renderer exists in this base: impulses pass through the agreed
  seam and emit one visible diagnostic per monotonic identity/seq when
  unhandled.
- Independent exact-base review: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/ff47dfa7-01-findings.md` (CLEAN; both lane findings
  closed).

### Phase 3: Rig Studio simulator parity and integrated verification

Depends on Phase 2's mixer and adapter, and on Wave 1 having merged.

- Route the Rig Studio SM simulator through the same
  `createLayeredClipMixer` on the Studio VRM, for `update` scripts and for
  legacy intents through the adapter with the Studio resolver. The
  simulator presets (`sm-presets.ts`) and the canonical simulator event IDs
  gain the Phase 1 event kinds (alerts, messenger, `ui:*`, lifecycle,
  `user:message_send`, `brain:state`, `session:switch`) with enum pickers,
  and the simulator context provides `ctx.pendingLaptopSwap` and
  `ctx.swapLaptop()` per (2564) and (2570), recording rather than
  rendering, and queues `clip:mark` from its mixer playback. These are
  also accepted in
  `studio.tab.open` / `studio.sm.focus` `event` parameters beside the
  sibling ticket's `clip_mark`. The simulator never changes
  `state.selectedKey`, the playhead, or the play state: the selection stays
  for UI inspection only. While the simulator runs, the Studio preview
  renders the mixer output; stopping it returns the preview to the selected
  clip at its playhead.
- Retire the hard-swap path: `createIntentPlayer`'s `start(key)` beats and
  `createStageDriver`'s snapshot/select/seek/restore chain, keeping only
  what the new path still needs, and rewrite `sm-stage-player.test.ts`,
  `sm-stage-driver.test.ts`, and `sm-playback.test.ts` to match.
- Update `ai-docs/manuals/companion-pet-rigging.md` (layered mixer,
  `MixerState`, sections from marks, return semantics, power rule,
  compatibility) and the release-compatibility row.

Verification: Studio unit tests proving each new event kind is a preset
and an accepted `event` parameter; that a simulated `session:switch` sets
`ctx.pendingLaptopSwap`, `ctx.swapLaptop()` clears it and is logged, and
marks from the simulator's mixer playback queue `clip:mark` while scrub
stays silent (2570); and that the simulator leaves
`selectedKey`, playhead, and play state untouched and that a scripted state
renders the same layer weights in Studio as in the live mixer for the same
inputs (shared module, same fake clock); a headless Chromium test on the
Studio with a local pack whose `update` script plays a looping base, a
masked one-shot overlay re-triggered by `seq`, and a named section,
checking the layer weights over time, that holding causes no Worker result
message, and that the selected clip is unchanged afterwards;
`go test ./internal/wsdashboard -run "TestCompanionRigStudio|TestRigStudio"`
and `npm --prefix agents-plugin-tool/frontend run verify` pass; every touched
file is under 40,960 bytes and LF-only.

### Result (45eaaaae5) - 2026-12-06

- Completed Studio simulator parity through the shared mixer/adapter, all
  43 presets and 31 event kinds, deterministic update smoke runs,
  pending-swap recording, bounded clip marks, and simulator diagnostics.
  Retired hard-swap selection/seek/restore playback. Owner selection,
  playhead and play state stay unchanged; stop restores its preview.
- Commit `9dc627fa` resolves the review's scheduling finding: production
  mixer frames run inside the existing Studio stage RAF through
  `setFrameDriver`, with no second browser frame loop. Unit and Chromium
  assertions cover attachment, stop and owner-state restoration.
- Updated the rigging manual and compatibility scenario. Source-backed
  fixture corrections preserve current UI/clip contracts; the unrelated
  daemon-test race was fixed by synchronizing only its test fakes
  (`cc052ebdf`).
- Final verification:
  - Frontend build and build check: 33 bundles pass; typecheck and
    `npm --prefix agents-plugin-tool/frontend run verify`: 1,861 pass,
    zero failures, three unrelated opt-in Chromium skips
    (`user-alert-render`, `overview-agents`, remote-chat `ui-palette`;
    each requires `WS_PLAYWRIGHT_MODULE`).
  - Root Node companion sweep: 550 pass, zero skips
    (`/tmp/ws-final-node-261206-followup.log`).
  - Affected Go race tests: `cmd/ws-mcp` passes (47.688 s);
    `internal/wsdashboard` passes (328.165 s), with
    `env -u WS_MCP_NAMESPACE go test -short -race -count=1`.
    Log: `/tmp/261206-companion-animgraph-wsdashboard-race.log`.
  - `env -u WS_MCP_NAMESPACE GOOS=windows go vet ./...`: passes
    (`/tmp/ws-final-windows-vet-261206-followup.log`).
  - Playwright/Chromium: all 20 Studio checks have passing executions,
    including mixer silent holds, masked overlay seq retrigger, named
    section, marks, swaps and owner transport; live Clip V2, stage,
    sandbox and sentinel acceptance also pass with zero browser skips.
    The corrected layout fixture passes across six viewport/theme states.
  - Exact-base hygiene: all 87 authored code files are strictly below
    40,960 bytes and LF-only; no added Go `time.Sleep`/`time.After`;
    `git diff --check` passes. Sibling stage-quad and scenery paths have
    no diff.
- Independent review of
  `92de71609abe1763f2e657527569c3b244fd3b20..45eaaaae5a92ff2d0b4bb99bcffeb5e1b63e5922`:
  `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/ff47dfa7-01-findings.md` (CLEAN).
  Initial findings: `51ca6010-01-findings.md`; all three Important findings
  are closed. No unresolved findings. No push, merge, or worktree release.

## Execution checkpoint - 2026-12-06 (mandatory retry stop)

Implementation checkpoint: `68b6265dffc15b030ea14b01f769463f15cf5eaa`,
on `impl/develop/mace-stock-colt`, exact base
`92de71609abe1763f2e657527569c3b244fd3b20`. No phase is complete;
this checkpoint is not a Result and must not land or release.

- Route continued the dispatched branch, with review allocation `lite`,
  merge target `develop`, and `merge_confirm: ask`. Ticket acquisition
  succeeded. Brain context prerequisites are ancestors of the exact base;
  Wave 1 is closed and present at that base. The sibling
  `dashboard-companion-rig-studio-stage-quad.js` and
  `frontend/src/scenery/*` were not edited.
- Pre-edit read-only audit completed for `createPlayer`, `buildContext`,
  `SandboxHost/createSandboxHost`, Worker protocol/bridge,
  `createIntentPlayer/createStageDriver`, classic clip runtime,
  state-machine wrapper, reflex, and co-lead public readers.
  Actual Studio controller files are `sm-session.ts`, `sm-panel.ts`,
  and `sm-smoke.ts`; the ticket names `sm-playback.test.ts`, not a
  production `sm-playback.ts`. No production spawn seam exists yet.
- Producer audit found the armed alarm list in
  `frontend/src/alarm-command.ts`, reached from
  `dashboard-composer-pickers.js`; notification wake citations do not
  themselves own the list. A future thin armed-count callback can reuse
  its existing snapshot reload without another fetch. Preserve the relay's
  transport `routeKind: session`; normalize separate script metadata.
  Actual window modes are `bottom|scene-front|menu-slot|menu-full`;
  setting time presets are `auto|day|golden|blue`.
- Saved partial work: additive SM types and red-first tests; pure
  `live-signals.ts` (unwired); alert audio extraction into
  `lib/user-alert-sound.ts`; incomplete shared player-slot extraction;
  Studio presets/controls/context patch types; co-lead pending appearance,
  epochs, update-path procedural swap suppression, and new swap tests.
- Known incomplete compilation contracts: `player-slot.ts` references
  unimplemented `playback.evalInto` and `EvaluateOptions.range/loop`;
  `layered-mixer.ts`, `legacy-adapter.ts`, `mixer-state.ts`, and
  `update-host.ts` do not exist. The new event union still needs
  DTO/exhaustive fixture adaptation. Worker/host/entry APIs are unchanged.
  No live wrapper/reflex/producer/rig or Studio mixer wiring has landed.
- Agreed implementation API, still unimplemented:
  `onMixerState(listener)`, `onSwapLaptop(epochListener)`,
  `startUpdateTicker(getCtx,onState?,getEpoch?)`, `setPaused(boolean)`,
  `isUpdateActive()`, `contract(): update|legacy|null`,
  `queueEvent(fullEventEnvelope)` (update only). Mixer:
  `createLayeredClipMixer(resolveProgram, {onDiagnostic,onMark,onSpawn})`,
  `setState(state,legacyPlayOptions?)`, `frame(dtSec,inputs,hooks)`,
  `suspend(boolean,entry?)`, `continuity/oneShot/state`; mark callback
  arguments `(name,clipKey,timeSec)`. Keep script MixerState fields exactly
  as Decisions; legacy options are internal and base-only.
- Verification read in this run: `npm ci` succeeded (10 packages,
  no vulnerabilities); delegated pre-change SM tests 89/89 and Clip V2
  tests 214/214 passed; delegated existing alert tests 21/21 passed after
  extraction. These do not establish a green final implementation.
  `git diff --check` passed and all 21 authored code files were audited
  LF-only and strictly below 40,960 bytes, with no added Go raw timer calls.
- Stop evidence: `node --test agents-plugin-tool/internal/wsdashboard/frontend-companion-update-swap.test.js`
  failed twice at the pending-deadline test's pre-deadline assertion
  (latest test line 84; output 6 pass / 1 fail). A meshless props fixture
  reports the laptop hidden, so the safe fallback commits early. The
  attempted factory replacement occurred after the co-lead module captured
  `createCoLeadProps`, and did not isolate visibility. The second
  same-root failure triggers Worker Protocol non-convergence:
  `blocked`, `next: retry`; no third attempt was made.
  Retry at a higher tier should inject the props factory before module
  evaluation or construct a real visible laptop fixture, then continue
  implementation and full verification.
- All implementation delegates stopped without commits; the parent saved
  their exact partial files in the checkpoint. Full frontend build,
  typecheck/unit suite, Go race suites, Windows vet, Chromium E2E,
  independent review, Results, and closure remain pending.
  Review report paths: none. No push, merge, or worktree release.


## Resolution (2026-12-06)

All three phases are complete and independently CLEAN against exact base92de71609abe1763f2e657527569c3b244fd3b20 through implementation45eaaaae5a92ff2d0b4bb99bcffeb5e1b63e5922. Verification evidence and compatibility decisions are recorded in each Result. The ready-ticket freshness advisory was inspected: the final ticket diff adds completion evidence only, with no design, phase-plan, or scope changes. Retained implementation branch; no push, merge, or worktree release.
