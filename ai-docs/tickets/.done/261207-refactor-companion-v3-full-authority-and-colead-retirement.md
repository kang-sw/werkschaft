---
title: "컴패니언 v3 스테이트 머신 완전 권한 이관 · 호스트 표정 제어 제거 · 선언형 bleed/reflex · 구 coLead 행동기 퇴역"
related:
  261207-bug-companion-state-machine-single-authority-and-transitions: "prerequisite (.done): gates (does not delete) legacy `S.coLead` choreography, every breakout including the `ask.open` / `session.error` bleed, and the 45 s doze timer while the script owns the base ((2714)=b, (2715)); its (2723)=a sends the declarative replacement and the code deletion here"
  261206-feat-companion-clip-mark-animnotify-spawn: "prerequisite (.done): `clip:mark` delivery, `MixerState.spawns` rendering, the built-in presets that bring back `zzz` and other FX, and the stage `pop()` entry the cue migration uses"
  261206-feat-companion-body-asset-director-and-pop-command: "coordinate (ready/, not a hard dependency): keeps `breakout` / `breakout_target` / `scenario` / `gesture` / `expression` as backward-compatible director vocabulary ((2587)) and tells the Director the Group 1 cues fire automatically ((2589)); after this ticket a directed breakout goes through the declarative pipe ((2728)), an expression-only directed beat shows nothing under `update` ((2810)=b), third-party `update` packs get no automatic cues ((2821)), and `phone_*` reflex holds drive nothing once the co-lead phone modes retire; whichever ticket lands second rewords the Director prompt lines for these"
  261207-feat-companion-laptop-bubble-top-left-and-scale: "coordinate (todo/, Track B): moves `laptop#top` and adds `CUE_SCALE` for Group 1 cues with no explicit `scale` in `pop()`; the default-pack cue spawns here pass no `scale` and anchor at `laptop#top`, and (2821) routes the `MixerState.spawns` path through the same default-scale helper `pop()` uses, so Track B's `CUE_SCALE` covers both paths; both tickets touch `dashboard-companion-vrm-spawn.js`, so the second to land rebases onto the shared helper"
  261206-feat-companion-animgraph-montage-declarative-mixer: "(.done) declarative `update` conductor, `MixerState`, Omitted fields and (2535) single behavior authority that this ticket completes"
  261201-research-companion-sandbox-state-machine-and-optimize-skill: "sandbox state-machine research; pack contract and Worker budgets any new `MixerState` field must respect"
  261127-refactor-split-oversized-multi-responsibility-files: "the actuator extraction and co-lead deletion keep `dashboard-companion-vrm.js` and `dashboard-companion-stage.js` under the 40,960-byte guard"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 5e47bbec6b76310c
sage-review-design-reviewed: 5e47bbec6b76310c
completed: 2026-12-08
---

# Companion v3 state machine: full authority, no host expression control, declarative bleed/reflex, and legacy co-lead retirement

## Background

The declarative `update` conductor (`.done/261206-feat-companion-animgraph-montage-declarative-mixer.md`,
(2535)) gives a pack script sole behavior authority while it exports
`update`. The prerequisite ticket
`261207-bug-companion-state-machine-single-authority-and-transitions` (now
`.done`, Results `677cf08ec`, `864509945`, Edition `15691328c`) enforces
that authority by gating the host's leftover choreography while the script
owns the base ((2714)=b, (2715)). It deletes nothing. (2723)=a assigns the
rest to this ticket:

1. Under a script base, the rail-alert `bleed` lean simply stops. Nothing
   declarative replaces it.
2. The host still controls expression, blink suppression and
   expression-keyed head cues.
3. The legacy `S.coLead` behavior and the `S.dozing` timer are still in the
   tree. They are dead under a script base but still run for base-omitting
   packs, legacy `onEvent` / `tick` packs, `{ fallback: true }`, and the
   built-in engine preference.

Paths are relative to `agents-plugin-tool/internal/wsdashboard/assets/`
unless they start with `agents-plugin-tool/` or `ai-docs/`. TypeScript paths
under `frontend/src/lib/` are relative to `agents-plugin-tool/`.
Coordinates are evidence at `5a64e3819`. Find edit targets by the named
symbol.

### 1. Host expression control

- **Passive beat faces.** The passive table maps posture activity to a
  face: `doze → idle_doze` + `zzz`, `replying` / `tool` / `permission →
  focused`, `error → cry` (`dashboard-companion-scenarios.js:13-26`). The
  stage picks the passive from `S.dozing` / `S.posture.activity`
  (`dashboard-companion-stage.js:738-739`).
- **`composeBeat` merge** (`dashboard-companion-state-machine.js:207-221`):
  - a directed priority-62 beat's `expression` wins even when the beat has
    no resolvable clip
  - an omitted script `expression` keeps the passive face
- **Director vocabulary.** `companionVrmExpressions` includes `oo` and
  `startled` (`agents-plugin-tool/internal/wsdashboard/companion_director.go:768`).
  The built-in scenarios inject `expression: "oo"`:
  - `attention_point` on `ask.open` (`dashboard-companion-builtins.js:27-37`)
  - `startled_poke` on `user.poke`
  - `drag_dangle` on `user.drag`

  `companionPhoneToneToExpression` maps `startled` / `surprised` / `oo` to
  `startled`
  (`agents-plugin-tool/internal/wsdashboard/companion_phone_actions.go:509-510`).
- **Procedural face overlays:**
  - co-lead `exprOverlay`: sleepy, dizzy*, knock, phone-buzz, yawn, …
    (`dashboard-companion-vrm-colead-frame.js:133-330`)
  - pose-beat overlays: `dizzy*` at `dashboard-companion-vrm-pose-beats.js:74,95,108`
    and `swap-*` at `:155,175,187`
  - both reach `VrmExpressionController` through `setCoLeadOverlay`
    (`dashboard-companion-vrm-avatar.js:621`)
- **Blink inferred from expression names:**
  - `BLINK_SUPPRESSED` is a set of expression names
    (`dashboard-companion-vrm-expr.js:45`). It gates auto-blink at
    `:244-246`. The only clip input is `this.clipReflexes?.get("blink")`.
  - Hardcoded per-state blink and angry weights live in the `update`
    switch: `idle_doze` (blink 1.0, `:419-422`), `focused` (0.15 / angry
    0.10, `:423-435`), `half_lid` (0.5, `:436`) and `cry` (0.22, `:448`).
  - Speech blink applies its own name sets, `EYE_CLOSING_STATES` and
    `EYE_CLOSING_OVERLAYS` (`dashboard-companion-vrm-speech.js:28-34`),
    checked in `isSpeechBlinkAllowed` (`:428-435`). That function also
    has target-based checks (blink targets above 0.05, `happy` / `sad` at
    or above 0.55), which remain after the name sets go. Equivalence with
    the name sets is not claimed; (2812)=a deletes the sets regardless.
- **Expression-keyed body cues:**
  - `headPitchCue` reads `S.activeExpression`
    (`dashboard-companion-vrm-avatar.js:574-578`)
  - `gazeScale` (`idle_doze` 0.15, `:625`) and `swayScale` (`focused`
    0.45, `:629`) apply on the non-co-lead path
  - `S.activeExpression` is set from the resolved beat
    (`dashboard-companion-vrm.js:649-650`)

### 2. Eye reflexes are inside the co-lead

- `createEyeBehavior` (saccades plus a 24 % double blink) lives in
  `dashboard-companion-vrm-motion.js:123`. The co-lead instantiates it
  (`dashboard-companion-vrm-colead-state.js:67`) and steps it
  (`dashboard-companion-vrm-colead-frame.js:275-283`), with `readingScan`
  (`:54-79`) and `thinkingCue` (`:100-101`) shaping gaze.
- The avatar's non-co-lead path creates a second instance only when the
  resolved saccade reflex is `on`; without a clip base it calls
  `baseEyes("auto")`, which clears that instance
  (`dashboard-companion-vrm-avatar.js#L706-L719`).
- Clip V2 has `reflex` tracks for `blink` / `saccade` / `lipsync` /
  `spring` × `auto` / `on` / `off`. The mixer picks the highest weight above
  0.5 (`frontend/src/lib/companion-clip-v2/mixer.ts:344-377`), but drops
  every non-bone/hips/expr cue from `blend:"add"` clips (`mixer.ts:112`).
  Both validators forbid reflex tracks in additive clips:
  `frontend/src/lib/companion-clip-v2/validate.ts:275` and
  `agents-plugin-tool/internal/wsdashboard/companion_pack_clips_v2.go:337`.
- `MixerState` has no reflex field. `TOP_KEYS` is `base, overlays, gaze,
  expression, spawns, nextTickMs, fallback`, and an unknown top key is
  warned and dropped
  (`frontend/src/lib/companion-state-machine/mixer-state.ts:44`, `:194`).

### 3. Imperative breakout and knock

- `fire` starts the rail-alert bleed on `ask.open` / `session.error`
  (`dashboard-companion-stage-signals.js:543-546`). Directed beats start
  a breakout through `command()` (`:502-508`).
- Every caller funnels into `triggerBreakout`
  (`dashboard-companion-vrm.js:757-790`), then into the co-lead's
  `triggerBreakout` / `abortBreakout`
  (`dashboard-companion-vrm-colead.js:637`, `:648`). The co-lead adds its
  own breakouts too: knock recoil (`:582`), the merong lean (`:623`,
  `:677`), and the idle prop-fetch roam.
- The rail-alert desk lock keys off the breakout reason string,
  `br.reason === "rail-alert"` (`dashboard-companion-vrm-avatar.js:656-663`).
- **Knock has two authorities.**
  - Host side: `knockBody` classifies the knock through co-lead
    `triggerKnock` (`wakeup_jolt` / `annoyed_tap` / `knock_startle`). Its
    sleepiness input reads co-lead state, `S.dozing` and the beat
    expression (`dashboard-companion-stage-signals.js:261-294`, `sleepy`
    at `:263-264`). It then POSTs `kind` / `count`. `triggerKnock` uses a
    4.0-second sliding window (expiry is strictly greater than 4 seconds)
    and threshold 3; `opts.sleepy` overrides its fallback of
    `overrideBeat === "sleepy" || lastActivity === "sleepy"`.
    Sleepiness wins before the annoyed test, clears the tap history and
    returns `wakeup_jolt` with count 1; annoyed also clears the history
    (`dashboard-companion-vrm-colead-state.js#L29`;
    `dashboard-companion-vrm-colead.js#L566-L600`).
  - Pack side: the default pack's `handlePointer` reacts to `ui:pointer`
    `poke` with its own `knock_startle`. It is urgent, which skips
    `wakeup_jolt` in `prependRecovery`, it has a 2,500 ms cooldown, and it
    is ignored while the brain works
    (`companion/default-pack/state-machine.js:614-624`, `:213-239`).

  So the POSTed kind and the clip the body plays can disagree.
  `ui:pointer` carries only `{ hover, action? }`
  (`frontend/src/lib/companion-state-machine/types.ts:222`, allowlist
  `:254`).

### 4. Host pop cues and idle/doze timers

- **Notification pop cues.** `S.runner.cue`
  (`dashboard-companion-scenarios.js:93-109`) pops the Group 1 presets
  `agent_spawn` / `agent_done` / `mail_sent` / `mail_new` at `laptop#top`
  (TTL 1,200 ms) on every script path, through the built-in cue scenarios
  `subagent_dispatch` / `subagent_return` / `mail_send` / `mailbox_bonk`.
  It is gated by the manifest's `notifications.auto_cues !== false`
  (`dashboard-companion-stage-signals.js:540-542`) and by a per-scenario
  `scenarios.<id>.disabled: true`
  (`ai-docs/manuals/companion-spawn-stickers.md:96-114`). This is the
  owner's (2577) in `.done/261206-feat-companion-clip-mark-animnotify-spawn.md:213`.
  `pop()` applies the Group 1 anchor and TTL defaults by preset ID
  (`dashboard-companion-vrm-spawn.js:297-319`). The `MixerState.spawns`
  path places entries with the entry's own `scale`
  (`dashboard-companion-vrm-spawn.js:276-279`). The default pack emits
  no spawns, including while asleep: `buildMixerState` declares only
  `idle_doze`, and the sleep clips contain marks but no spawn opcode;
  marks require a script response to spawn anything
  (`companion/default-pack/state-machine.js#L736-L793`;
  `rg -n "zzz|spawns|clip:mark" agents-plugin-tool/internal/wsdashboard/assets/companion/default-pack/state-machine.js` returns nothing;
  `companion/default-pack/clips-v2/sleepy.clip2.json`,
  `companion/default-pack/clips-v2/sleepy_deep.clip2.json`). Studio mirrors the host pass in `createStudioCuePreview`
  (`frontend/src/lib/companion-rig-studio-author/sm-spawn-preview.ts:8-25`).
  The shipped optimize prompt tells authors that the host pops these
  "whatever the script does"
  (`companion/state-machine/optimize-prompt.md:17`).
- **Doze timer.** `S.dozing` (`dashboard-companion-stage.js:261-265`,
  `:738-739`, `:776`), `computeDozing` and `phoneWake`'s `dozeWakeUntil`
  (`dashboard-companion-stage-signals.js:246-259`), and `awayDoze`
  (`dashboard-companion-stage.js:708`).
- **Frame-rate tiers.** The tiers read exactly `co.breakoutActive`,
  `co.phoneMode`, `co.knockActive`, `co.swapActive`,
  `co.dizzyActive` and `co.browseMotionActive`; non-docked render
  mode also activates breakout, while view playback, posture/away-doze,
  clip one-shot, speech, quip and displacement also affect activity
  (`dashboard-companion-stage.js:699-718`, constants at
  `dashboard-companion-stage-signals.js:11-14`).
- **Idle cadence.** The 45 s `idle.long` cadence (`S.nextIdle` /
  `S.lastBusy`, `dashboard-companion-stage.js:733-734`) feeds `ui:idle
  { idleMs }`, but the current `update` translation passes only
  `typing`, so the missing idle duration normalizes to 0 rather than the
  elapsed 45 s (`dashboard-companion-state-machine.js#L614-L617`;
  `frontend/src/lib/companion-state-machine/classic-map.ts#L192-L196`).
  The default pack's idle routine consumes it
  (`companion/default-pack/state-machine.js:958-964`).

### 5. Legacy contracts and the co-lead module

- **Fallback paths.** All of these fall back to the classic runner and
  `S.coLead` choreography:
  - a legacy `onEvent` / `tick` script (`wrapRunner`,
    `dashboard-companion-state-machine.js:616-662`)
  - a `{ fallback: true }` / diagnostic fallback (`:706-718`, `:804-811`)
  - a load failure (`start()`, `:767-790`)
  - the built-in engine preference `prefersBuiltin` (`:416-418`)
  - a pack whose own declared `stateMachine` is missing or never loaded.
    It is not `eligible` and stays on the classic runner without calling
    `start()` (`:434-440`, `:896-907`). Inheritance does not reach it,
    because a declared name blocks the base script
    (`companion_pack_base_override.go:139-144`).
- **Server side.** The embedded default pack is served only through the
  pack route of a `ws-companion-vrm/v1` pack that inherits it
  (`agents-plugin-tool/internal/wsdashboard/companion_pack_base_override.go:19-20`,
  `:89-91`; route at `companion_state_machine_routes.go:44`).
- **`dashboard-companion-vrm-colead.js` mixes behavior with props.**
  - Behavior: activity weights, `triggerKnock` (`:566`), `triggerGesture`
    (`:610`), `triggerBreakout` / `abortBreakout`, `setPhoneState`
    (`:655-679`), the session-switch dizzy (`:425-478`), phone-arm IK and
    ghost-palm sync (`:67-80`).
  - Props and swap: `createCoLeadProps` anchors, calibration and laptop
    objects, the laptop accent and seed, and
    `setUpdatePathActive` / `commitLaptopSwap` / `setSessionSwitchCallback`.
- **Shared pose library.** `vrmCoLeadPose`
  (`dashboard-companion-vrm-pose.js:472-487`) is shared:
  - `computePalmFrame` / `phasesFor` (`dashboard-companion-vrm-clip-rig.js:129`, `:753`)
  - `FINGER_PRESETS` (`dashboard-companion-vrm-ik.js:119`)
  - `FINGER_BONES` (`dashboard-companion-vrm-avatar.js:25`)
  - the neutral Studio base (`dashboard-companion-rig-studio-preview.js:23-24`)

  Only `classifyActivity` (`:202-232`) and the activity terms of
  `computeCoLeadTargets` are behavior.
- **Load order.** `pages.go:210-212`
  (`agents-plugin-tool/internal/wsdashboard/pages.go`) lists the co-lead
  scripts.

## Decisions

### Inherited (confirmed elsewhere)

- **(2535) single behavior authority**
  (`.done/261206-feat-companion-animgraph-montage-declarative-mixer.md`): while a
  script exports `update`, the host applies no out-of-band behavior
  override.
- **(2714)=b gate set, (2715), (2716), (2719), (2721)** (prerequisite
  ticket): the host gates under a script base, the doze timer is off, the
  default pack declares `idle_doze` only while asleep, and only a directed
  beat with a resolvable clip owns the base (`resolveDirectedClip` /
  `hasDirectedClip`).
- **(2723)=a**: the declarative replacement and the deletion belong to this
  ticket.
- **`policy.cosmetic-avatar-max-t1` ((2518))**
  (`ai-docs/manuals/release-compatibility.md:212-222`): purely cosmetic
  companion presentation changes cap at T1. Every change here is
  presentation-only and must not crash the daemon or corrupt a store.

### Owner decisions for this ticket

- **(2809)=a** Proceed with Stage 2 `ready/` promotion: complete v3 full
  authority and retire `S.coLead` choreography and `S.dozing`.
- **(2810)=b** Remove host-side expression control completely. The Clip V2
  assets stay untouched (`knock_startle.clip2.json`,
  `wakeup_jolt.clip2.json`, `dizzy.clip2.json`, …). Concretely:
  - Remove `oo` / `startled` from `companionVrmExpressions` and from
    `attention_point` / `startled_poke` / `drag_dangle` in
    `dashboard-companion-builtins.js`.
  - In `composeBeat`, a clip-less directed beat or the host posture never
    sets the face. Under `update` the face is the directed resolvable-clip
    beat's `expression` when it has one, otherwise `MixerState.expression`,
    otherwise neutral `idle`.
  - Delete the co-lead `exprOverlay` and every pose-beat `exprOverlay`.
  - Delete the passive-table faces and the `S.posture.activity` → face
    injection (`dashboard-companion-scenarios.js`,
    `dashboard-companion-stage.js`).
  - Rejected: (2727)a (host posture face kept as a fallback when
    `expression` is omitted). Rejected: (2727)c (host face as a weighted
    overlay under the script face).
- **(2811)=a** `clap_attention` stays on `ask.open` and on alarm alerts. The
  rail-alert bleed comes back declaratively through
  `MixerState.breakout` ((2726)=a, (2728)=a below).
- **(2812)=a** (supersedes (2727)) Add
  `MixerState.reflex?: { blink?: "auto" | "off" | "on", saccade?: "auto" | "off" | "on" }`.
  - Tier T0: an older host drops the unknown top key with a warning
    (`mixer-state.ts:194`), and an omitted field means `"auto"`.
  - There is no one-shot `blinkSeq`. Expressive blinks are authored as
    Clip V2 `["expr", "blink", …]` keys at 60 fps.
  - `blend:"add"` overlays may carry `reflex` cues: the mixer passes them
    (`mixer.ts:112`), and both validators accept them.
  - Delete `BLINK_SUPPRESSED` and `EYE_CLOSING_STATES` /
    `EYE_CLOSING_OVERLAYS`. The `update` switch no longer derives blink
    gating from expression names; the merge rules are (2819).
  - A standalone 60 fps blink/saccade actuator built from
    `createEyeBehavior` replaces the co-lead-owned one. `readingScan` and
    `thinkingCue` are deleted.
  - `reflex` propagates to Rig Studio
    (`frontend/src/lib/companion-rig-studio-author/sm-stage-driver.ts`,
    `dashboard-companion-rig-studio-preview.js`) and to the
    `sm-mixer-parity` tests.
- **(2725)=a** Replace, then delete: legacy `onEvent` / `tick` packs,
  `{ fallback: true }`, load or runtime failure, and the built-in engine
  preference run the embedded default pack's `update` (the built-in default
  conductor). Then the `S.coLead` behavior and `S.dozing` are deleted.
  - Tier: T1 under (2518), because those packs render differently but no
    store or wire shape breaks.
  - Evidence: `dashboard-companion-state-machine.js:416-418`, `:616-662`,
    `:706-718`, `:767-811`.
  - Update row 41 of `ai-docs/manuals/release-compatibility.md` and
    `ai-docs/manuals/companion-pet-rigging.md`.
  - Rejected: (2725)b (freeze the legacy code in a lazily loaded module),
    because the code and its size cost would stay indefinitely. Rejected:
    (2725)c (omitted `base` behaves as `base: null`), because it breaks the
    Omitted-fields base contract for third-party packs.
- **(2726)=a** (confirmed via (2811)=a) Add
  `MixerState.breakout?: { mode: "bleed" | "roam" | "docked", target?: string, reason?: string, durationMs?: number, seq: number }`.
  - Deduped by `seq` like `spawns`. A breakout fires once per new `seq`.
  - `mode: "docked"` aborts an active breakout.
  - The host keeps its viewport guards: the rail must be visible, the
    document visible, and no modal dim.
  - The desk lock keys off the declared `target` (`"rail-alert"`).
  - Older host: the field is warned and dropped, so the pack gets no lean
    (T1 display-degraded).
  - Rejected: (b) a Clip V2 breakout opcode, which changes both validators.
    Rejected: (c) a reserved overlay clip ID, which overloads overlay
    identity with viewport behavior.
- **(2728)=a** (confirmed via (2811)=a) Only a directed beat with a
  resolvable clip ((2719)) may carry a breakout. It enters the same breakout
  actuator as `MixerState.breakout`, so one code path drives the
  controller. A clip-less directed beat's `breakout` is ignored under
  `update`.
  - Rejected: (b) a new event kind for the script.
  - Rejected: (c) dropping the director's `breakout` entirely.
- **(2830)=a** (owner, 2026-12-07) A runtime `{ fallback: true }` stays
  reversible.
  - While the pack reports fallback, a lazily created second sandbox host
    runs the built-in default conductor on the same event stream and drives
    the rig.
  - The pack's script keeps running and receiving events. Its next
    non-fallback state tears the fallback sandbox down and takes the rig
    back.
  - The rig applies `MixerState` from one source at a time: the pack, or
    the fallback sandbox.
    - On every authority switch (fallback sandbox created or disposed),
      the `seq` dedupe for `spawns` and `breakout` resets, or is keyed per
      source. A returning pack with lower `seq` values is therefore never
      suppressed.
    - `classifyKnock`'s `asleep` input reads the `MixerState` that
      currently drives the rig.
  - T0 for pack semantics: `ai-docs/manuals/companion-pet-rigging.md:308`
    ("restores built-ins until the next desired state") stays true, with
    "built-ins" now meaning the default conductor.
  - Rejected: (b) one-way fallback until the rev changes or the page
    reloads, a T1 contract change. Rejected: (c) static sentinel only
    during fallback, which would reopen (2725)=a.
- **(2831)=a** (owner, 2026-12-07) Reverse the clip-mark ticket's (2577):
  the four Group 1 notification cues move off host `S.runner.cue` into
  default-pack `MixerState.spawns[]`, with the `ctx.notifications` opt-outs
  and the shared default-scale helper. T1 under (2518). Detail in (2821).
- **(2835)=a** (lead-confirmed technical) Add a passthrough event kind
  `mail:received` with an empty payload, emitted for each lead `mail.recv`,
  mirroring `mail:sent` (`frontend/src/lib/companion-state-machine/live-signals.ts:79`).
  - Additive union member, T0: an older pack ignores the kind, and an older
    host never emits it.
  - The default pack pops `mail_new` on it. `messenger:unread` keeps
    meaning the companion Brain messenger count.
  - Rejected: (b) a polled counter `ctx.lead.mailReceived`, which lags to
    the next tick. Rejected: (c) bumping `messenger:unread`, which
    conflates the two counts
    (`frontend/src/lib/companion-state-machine/classic-map.ts:128-131`).
- **(2729), updated by (2820)**: one knock classifier serves the knock
  FX/label/POST and the default pack. (2729)a's "effective expression"
  sleep input is replaced by the script-declared face.
  - Rejected: (b) a script round trip for the POSTed kind.
  - Rejected: (c) always POST `knock_startle`.

### Derived decisions (consequences of the confirmed decisions above)

- **(2817) [announced, consequence of (2810)=b] Default-pack faces.** The
  default pack declares the faces the passive table showed
  (`dashboard-companion-scenarios.js:13-26`), keyed on the lead phase
  (`state.leadPhase`, `LeadPhase` in `types.ts:9`), not on the companion
  Brain phase. First match wins:
  1. asleep → `idle_doze`
  2. `leadPhase === "error"` → `cry`, for as long as the phase holds. This
     is a steady face, not tied to the one-shot `lead:error` reaction,
     which returns null during Brain work
     (`companion/default-pack/state-machine.js:489`).
  3. `leadPhase` ∈ {`replying`, `tool`, `permission`} → `focused`
  4. otherwise the field is omitted (neutral `idle`). The Brain phase adds
     no face, as the passive table had none.

  It declares `reflex: { blink: "off" }` with `idle_doze`; it does not set
  it for `focused` or `cry`. Clip `expr` tracks keep their own faces.
  Third-party `update` packs that omit `expression` now render `idle`
  instead of the posture face. That is T1 under (2518) and is a change to
  the Omitted-fields contract for `expression` only.
- **(2818) [technical] Scope of the `oo` / `startled` removal.**
  - Removed from the director-facing vocabulary:
    `companionVrmExpressions`, builtin beats,
    `companionPhoneToneToExpression` (`startled` / `surprised` / `oo` now
    map to `""`, no expression), `dashboard-companion-guide.js`, and
    `companion/state-machine/reference.js`.
  - Kept in the renderer preset tables (`VRM_EXPRESSIONS`,
    `STATE_ATTENUATION`): kept tables over deleting them, because a
    third-party pack may still declare these names in
    `MixerState.expression` or `expressionMap`. A preset table is
    rendering, not host control, so keeping it costs nothing and avoids a
    T1 break for those packs.
- **(2819) [technical] Blink and saccade merge rules in
  `VrmExpressionController`.** Evaluated per reflex (`blink`, `saccade`)
  each frame:
  1. Clip V2 reflex: the mixer's resolved reflex across base and every
     overlay, additive ones included. An `on` / `off` cue decides. An
     `auto` cue, or no cue, defers to the next layer.
  2. `MixerState.reflex.<name>`: `on` / `off` decides, `auto` or omitted
     defers.
  3. Default: `on`.

  - The expression preset's lid weights (`idle_doze` 1.0, `half_lid` 0.5,
    `focused` 0.15 + angry 0.10, `cry` 0.22) stay part of the face, but
    they no longer gate the pulse. The final blink weight is
    `max(presetLid, pulse)`, and `pulse = 0` when blink resolves `off`.
  - When any active clip emits an `expr` cue named `blink`, that value
    replaces both the preset lid and the pulse for that frame.
  - Speech blink applies when blink resolves non-`off`. The name sets are
    gone, and its existing target checks stay.
  - Saccade `off` freezes micro-saccades. Gaze targets still apply.
  - Rejected: making `MixerState.reflex` outrank clip reflex. A clip is
    authored against its own timing, so it is the narrower and later
    authority.
- **(2820) [technical, updates (2729)] Unified knock authority.**
  - A pure host classifier `classifyKnock({ nowMs, taps, asleep })` returns
    `{ kind, count }`. It keeps today's `triggerKnock` order and window:
    1. `asleep`: clear the tap history and return `wakeup_jolt` with
       count 1.
    2. Otherwise, record the tap in the 4.0 s sliding window (a tap
       expires only when strictly older than 4 s). On the 3rd tap, clear
       the history and return `annoyed_tap`.
    3. Otherwise return `knock_startle`.

    `asleep` means the script declared `idle_doze`
    (`S.mixerState.expression === "idle_doze"`). It no longer reads co-lead
    state or `S.dozing`. Rejected: the annoyed test before sleep, which
    would change today's precedence for no gain.
  - Ordering and plumbing:
    - `knockBody` classifies first, then reports
      `pointer: { hover, action: "poke", knock }`. Today it reports before
      it classifies (`dashboard-companion-stage-signals.js:270-271`).
    - `live-signals.ts` rebuilds `ui:pointer` from `hover` / `action` only
      (`frontend/src/lib/companion-state-machine/live-signals.ts:202-203`).
      It must pass `knock` through.
  - `knockBody` uses that one result for the FX ring, the label, `POST
    /api/companion/knock` (schema unchanged) and a new additive
    `ui:pointer` payload field, `knock: { kind, count }`. The
    `EVENT_PAYLOAD_KEYS` entry becomes `["hover", "action", "knock"]`. This
    is T0: older packs ignore the field.
  - The default pack plays exactly `knock.kind` for every classified poke.
    There is no cooldown drop and no brain-phase drop, and `wakeup_jolt`
    also wakes the pack. It then returns to the steady step of the current
    phase. A poke without `knock` (an older host) keeps today's
    `knock_startle` path.
  - An additive knock overlay (`knock_startle`) plays over the current
    steady base: the phone step while the Brain works, the laptop step
    otherwise. The additive branch of `buildMixerState` must stop forcing
    `laptopSteadyStep()` as the base for it
    (`companion/default-pack/state-machine.js:742-753`).
  - Rejected: keeping the pack's own classification, which is the
    split-brain this removes.
- **(2821) [policy, confirmed by (2831)=a] Notification cues move into the
  pack.** This supersedes the owner's (2577) "cues stay on under `update`
  scripts". After (2725)=a every
  rendering path runs an `update` script, either the pack's or the
  built-in default conductor, so Phase 4 deletes the host cue pass.
  - While `update` is active, the host `S.runner.cue` pass does not run.
  - The default pack emits each cue as a `MixerState.spawns` entry
    `{ id, kind: "particle", assetId, anchor: "laptop#top", ttlMs: 1200, seq }`
    with no `scale`:
    - `agent_spawn` / `agent_done` on a `lead:tool_activity`
      subagent-count rise / fall
    - `mail_new` on `mail:received` ((2835)=a). A
      `messenger:unread` rise is not that signal: its `unreadCount` is the
      companion Brain messenger's count, which lead mail never changes
      (`dashboard-companion-state-machine.js:459-467`,
      `dashboard-companion-stage-signals.js:333-354`).
    - `mail_sent` on `mail:sent`
  - Cue spawns are emitted from the event handler itself into a pending
    spawn list that the next `MixerState` drains. They do not go through
    the body candidate: `handleSubagentDelta` returns null during Brain
    work (`companion/default-pack/state-machine.js:524`), and candidates
    can lose arbitration.
  - Emission must survive the unchanged-state shortcut. `buildMixerState`
    returns null when its key is unchanged (`:744-745`, `:773-774`). The
    key therefore includes the pending spawn `seq`s, the `breakout.seq` and
    the `reflex` values, or those fields bypass the shortcut. This applies
    to cues, the (2826) `zzz` cadence, `breakout` and `reflex` alike.
  - Group 1 sizing is shared: the `MixerState.spawns` placement takes its
    default scale from the same helper `pop()` uses, keyed by `assetId`.
    Then a script cue and a host pop render identically, and Track B's
    `CUE_SCALE` lands in one place.
  - The opt-outs survive as an additive context field,
    `ctx.notifications?: { autoCues: boolean, disabled: string[] }`:
    - `autoCues` is false only when the manifest says
      `notifications.auto_cues: false`
    - `disabled` lists the Group 1 preset IDs whose cue scenario is
      `disabled: true`

    The default pack skips a cue when `autoCues` is false or its preset ID
    is in `disabled`. A same-ID manifest sticker still restyles the cue,
    because the spawns path resolves `stickerDef(assetId)` first.
  - Third-party `update` scripts own their cues. The host no longer pops
    for them: T1 under (2518). `optimize-prompt.md:17` is reworded.
  - Studio mirrors this: `createStudioCuePreview` stops popping under the
    `update` contract, and the simulated `ctx` carries `notifications`.
  - Rejected: a host spawn filter keyed by cue ID, because it would
    silently drop a script's deliberate spawn of the same ID.
- **(2826) [announced, consequence of (2715) and (2810)=b] The sleep `zzz`
  moves into the default pack.** The prerequisite's (2715) assigns "having
  the default pack's sleep emit a zzz spawn" to this ticket, and (2810)=b
  deletes the passive `fx: "zzz"` that drew it.
  - While asleep, the default pack emits
    `{ id: "sleep_zzz", kind: "particle", assetId: "zzz", ttlMs: 2400, seq }`
    at the preset default anchor (`head#side`). It emits on sleep entry,
    then every 3,000 ms through `nextTickMs`.
  - On waking it emits `{ id: "sleep_zzz", action: "despawn", seq }`.
  - Clip assets stay untouched: no spawn opcode is added to
    `sleepy.clip2.json` / `sleepy_deep.clip2.json`.
  - Technical: a script cadence over `clip:mark`-driven spawns. The sleep
    clips' marks are not spaced for a bubble rhythm, and a mark handler
    would tie the bubble to whichever clip variant is playing.
- **(2822) [technical, consequence of (2715) and (2725)=a] Idle and
  frame-rate cleanup.**
  - Keep the 45 s `ui:idle` cadence (`S.nextIdle` / `S.lastBusy`), because
    `ui:idle` is in the event union and the default pack consumes it.
  - Leave `idleMs` delivery as it is today (normalized to 0 on the `update`
    path); fixing it is out of scope. The default pack accumulates idle
    time from `timer:tick`
    (`companion/default-pack/state-machine.js:1035`) and only takes the
    `max` with a reported value (`:959-961`), so its idle routine does not
    depend on the reported duration. Rejected: computing the elapsed idle
    in the translator, which changes nothing the default pack renders and
    adds a moving part.
  - Delete `S.dozing`, `dozeWakeUntil`, `computeDozing`, `phoneWake`'s doze
    refresh, `awayDoze`, `beats.doze` and the `sessionInactive && !S.dozing`
    mask.
  - The frame-rate tiers keep their constants and read effective activity
    instead of `co.*`:
    - BREAKOUT: the breakout actuator is active
    - ACTIVE: a clip one-shot or a non-loop overlay is playing, a laptop
      swap is active, the knock FX is live, or speech is active
    - otherwise IDLE after `VRM_IDLE_AFTER_MS`
- **(2823) [technical, consequence of (2725)=a] Built-in default conductor
  delivery.**
  - A new read-only route, `GET /api/companion/default-pack/state-machine`,
    serves the embedded default script (`companionBase()`) with its digest
    as the rev. The existing same-package return value exposes `script []byte`
    and `scriptDigest string`, initialized once from the embedded catalog
    (`agents-plugin-tool/internal/wsdashboard/companion_pack_base_override.go#L27-L66`). This is T0 additive; frontend and daemon ship as one
    build. Rejected: duplicating the script as a dashboard asset, which
    creates two sources of truth.
  - The stage loads this script whenever:
    - the pack script is legacy-contract
    - it fails to fetch or load
    - the pack declares a `stateMachine` that is missing or never loaded
      (the non-`eligible` path)
    - the built-in engine preference is set

    A runtime `{ fallback: true }` follows (2830)=a: a second sandbox,
    torn down on the pack's next non-fallback state.
  - If the built-in conductor itself fails to load or reports `fallback`,
    the stage shows the static sentinel selection with no behavior and no
    cues, and reports `fallback` once. It does not retry in a loop.
  - The pack's own catalog and clips still resolve through the existing
    catalog. A clip ID the pack lacks falls through the existing sentinel
    selection.
  - Clip availability is a fact, not a new rule. Every supported pack is
    `ws-companion-vrm/v1`; 2D `ws-companion/v1` packs are rejected
    (`agents-plugin-tool/internal/wsdashboard/companion_pack_schema.go:15-20`).
    Every such pack inherits the embedded base, so a default-pack clip ID
    resolves pack-first, then from the embedded base
    (`resolveEffectiveClipV2`, `companion_pack_base_override.go:180-192`).
    A key the pack overrides locally plays the pack's own clip. No extra
    clip mapping is added.
  - A base-omitting `update` pack gets the static sentinel selection as its
    passive base, with no co-lead weights.
- **(2824) [technical, consequence of (2810)=b] Expression-keyed body
  cues.** Delete `headPitchCue` keyed on `S.activeExpression`, and the
  `idle_doze` `gazeScale` and `focused` `swayScale`. The constants become
  0 / 1 / 1, and clips own head poses. No `S.activeExpression` read
  remains in the avatar. Studio's `headPitchCue` parameters
  (`dashboard-companion-rig-studio-preview.js:5`,
  `dashboard-companion-vrm-studio.js:25`) are removed with them.
  Rejected: moving the cues into expression metadata, which would bring
  the expression-to-body coupling back.
- **(2825) [technical] The actuator module.** A new
  `dashboard-companion-vrm-actuators.js` exposes `C.vrmActuators =
  { createEyeActuator, createBreakoutActuator, classifyKnock }`.
  - `createBreakoutActuator` wraps the existing `createBreakoutController`
    and the viewport transition (`dashboard-companion-vrm-viewport.js:478`).
    It applies the breakout `poseDelta` additively after the mixer pose,
    and it exposes `{ active, target }` for the desk lock and the tiers.
  - The module is loaded in `pages.go` before
    `dashboard-companion-vrm-avatar.js`.
  - Kept, because they serve authored clips:
    `dashboard-companion-vrm-clip-solvers.js` `createKeyboardReach` /
    `createDeskArmLock`.
  - Deleted: avatar-level keyboard reach driven by co-lead `keyboardW`,
    phone-arm IK, and ghost-palm sync, because they lose their only
    driver.

## Constraints

- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
  - TypeScript under `agents-plugin-tool/frontend/src/lib/` builds through
    `node agents-plugin-tool/frontend/build.mjs --install`. Never hand-edit
    `assets/generated/`.
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
  - Row 41 (`:147`) is amended for `MixerState.reflex` (T0: an older host
    drops the unknown key), `MixerState.breakout` (T1 display-degraded: an
    older host drops it and the pack gets no lean, per (2726)), the
    additive `ui:pointer.knock`, the `mail:received` kind (T0) and
    `ctx.notifications`, the relaxed additive-clip reflex rule (T1 for
    older validators that reject such a clip), and (2725)=a / (2817) /
    (2821) (T1 cosmetic).
  - The cosmetic policy text (`:212-222`) is cited, not changed.
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
  - Tests are event-driven with bounded waits. No new real-time sleeps.
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
  - Nothing is allocated per frame in the eye or breakout actuator. There
    is no redundant `setState` on the render path. The new route reads
    embedded memory only.
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
  - Knock FX and the label keep their current tokens. No new UI surface.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
  - These files ship downstream and carry no ticket stems or decision IDs:
    - the default pack
    - `companion/state-machine/reference.js` and `optimize-prompt.md`
    - `dashboard-companion-guide.js`
    - `ai-docs/manuals/companion-pet-rigging.md`
    - `ai-docs/manuals/companion-spawn-stickers.md`
- Manual (companion domain): ai-docs/manuals/companion-pet-rigging.md
  - Update Runtime Playback (`:142-147`) and the Declarative conductor
    section (`:294-365`): `breakout`, `reflex`, the face rule, the merge
    rules, and the built-in default conductor.
- Manual (companion domain): ai-docs/manuals/companion-spawn-stickers.md
  - The Notification cues section (`:95-115`) moves the cue pass into the
    default pack and restates both opt-outs (`:107-110`).
  - The Built-in presets section notes the default pack's sleep `zzz`.
- **Source size and line endings.** Every hand-written source file stays
  strictly under 40,960 bytes and LF-only. Never edit `.gitattributes`.
  Blob bytes at `5a64e3819`:

  | File | Bytes | Headroom | Note |
  |---|---:|---:|---|
  | `dashboard-companion-stage.js` | 40,793 | 167 | net ≤ 0 per phase; Phases 2 and 4 delete the face and doze blocks |
  | `dashboard-companion-state-machine.js` | 39,876 | 1,084 | Phase 1 plumbing; move helpers out before exceeding |
  | `dashboard-companion-vrm.js` | 39,769 | 1,191 | Phase 3 moves breakout wiring to the actuator module; Phase 4 deletes the co-lead wiring |
  | `dashboard-companion-stage-signals.js` | 37,760 | 3,200 | knock, cue gate, doze deletion |
  | `dashboard-companion-vrm-avatar.js` | 37,653 | 3,307 | body-cue deletion, actuator calls |
  | `dashboard-companion-vrm-colead.js` | 35,299 | 5,661 | Phase 4 shrinks it to props + swap |
  | `companion/default-pack/state-machine.js` | 33,998 | 6,962 | faces, reflex, breakout, knock, cues |
  | `dashboard-companion-vrm-motion.js` | 25,449 | 15,511 | `createEyeBehavior` reused |
  | `dashboard-companion-vrm-pose.js` | 25,091 | 15,869 | `classifyActivity` deletion |
  | `dashboard-companion-vrm-speech.js` | 23,369 | 17,591 | name-set deletion |
  | `dashboard-companion-vrm-expr.js` | 22,784 | 18,176 | merge rules |
  | `dashboard-companion-vrm-colead-frame.js` | 21,039 | 19,921 | deleted or reduced in Phase 4 |
  | `frontend/src/lib/companion-state-machine/types.ts` | 16,480 | 24,480 | new fields |
  | `frontend/src/lib/companion-clip-v2/mixer.ts` | 16,277 | 24,683 | additive reflex pass |
- **Untouched:**
  - the Go brain route and the `POST /api/companion/knock` request schema
  - the laptop-swap pending/commit semantics (`setUpdatePathActive`,
    `commitLaptopSwap`, `setSessionSwitchCallback`)
  - Clip V2 asset files
  - the Puppeteer hold
  - `phone_putdown` in the reflex
  - Track B's `CUE_SCALE` value and `vrm-props-math.js` `laptop#top`
    change. This ticket only extracts the shared default-scale helper in
    `dashboard-companion-vrm-spawn.js` ((2821)).
- **Rig Studio parity.** Every new `MixerState` field renders the same way
  in Studio (`frontend/src/lib/companion-rig-studio-author/sm-*.ts`), and
  `sm-mixer-parity` / `sm-playback` stay green.

## Prior Decisions

- 261207-bug-companion-state-machine-single-authority-and-transitions (2026-12-07, Decisions (2715)): "Having the default pack's sleep emit a zzz spawn belongs to the follow-up" — bearing: supports
- 38f22892c (2026-12-07, commit): "Use candidate body deltas instead of optimistic mutations or state snapshot/restore so refused or losing actions cannot change posture or skip idle stages." — bearing: constrains
- 261206-feat-companion-clip-mark-animnotify-spawn (2026-12-07, commit ee9026b4d): "Host cue pass runs at stage-signals.fire before wrapped runner.fire, covering no-script, legacy null/non-null and active update paths" — bearing: contradiction-candidate
- 261206-feat-companion-animgraph-montage-declarative-mixer (2026-12-06, commit 36d7874b9): "Continue the user-authorized all-three-phase retry from checkpoint 4a4764db0 against exact base 92de71609abe1763f2e657527569c3b244fd3b20" — bearing: constrains
- 261205-feat-companion-full-body-sentinel-clip-v2-hooks (2026-12-06, commit 8a54c87e4): "preserve procedural swaps and additive layers while clip-owned bones and props yield correctly." — bearing: constrains
- 8c7a62128 (2026-12-03, commit): "Behavior-preserving split of dashboard-companion-vrm-colead.js" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | stage, stage-signals, state-machine, scenarios, builtins, vrm, vrm-avatar, vrm-expr, vrm-speech, vrm-colead*, vrm-pose*, vrm-motion, new vrm-actuators, default pack, Go director/phone/route, TS mixer/validate/types/mixer-state/dto/Studio, three manuals |
| scope.surface | cross-module | pack contract (`MixerState`, event payload, ctx), stage host, VRM rig, Go route/validator, Studio simulator |
| scope.new_public_symbol | yes | `C.vrmActuators`, `GET /api/companion/default-pack/state-machine`, `MixerState.breakout` / `reflex`, `ui:pointer.knock`, `ctx.notifications` |
| scope.new_type_contract | yes | additive `MixerState` fields, event payload field, ctx field |
| scope.test_surface | new-files | Phase 2 new actuator node test; existing frontend-companion-host-authority.test.js, TS normalizer/mixer tests and Go/browser tests |
| complexity.reuse_points | confirmed | `createBreakoutController`, `createEyeBehavior`, `createDeskArmLock`, Clip V2 reflex resolution, `spawns` seq dedupe, `companionBase()` |
| complexity.side_effect_risk | high | deletes behavior legacy, fallback and base-omitting packs render today |
| risk.correctness | high | blink/face/knock behavior moves authority; script base, omitted base, legacy, fallback and builtin paths |
| risk.fit | high | stage.js has 167 bytes of headroom, state-machine.js 1,084 |
| risk.test | high | unit, TS mixer, Go, Studio parity and Chromium coverage across pack contracts |
| risk.security_or_contract | moderate | pack-facing contract; T1 cap under the cosmetic policy |

## Phases

The phases are sequential. Each one leaves `npm --prefix
agents-plugin-tool/frontend run verify` and the targeted Go tests green.

### Phase 1: Contract surface (additive, no rendering change)

Goal: every new pack-facing field exists end to end. The default pack does
not use any of them yet.

- **`types.ts`.**
  - Add `MixerState.breakout`, `MixerState.reflex`,
    `ui:pointer.payload.knock?: { kind: "knock_startle" | "wakeup_jolt" | "annoyed_tap"; count: number }`
    and `ctx.notifications?: { autoCues: boolean; disabled: string[] }`.
  - Add `knock` to `EVENT_PAYLOAD_KEYS["ui:pointer"]`.
- **`mixer-state.ts`.**
  - Add `breakout` and `reflex` to `TOP_KEYS`.
  - Normalize `breakout`: known `mode`; `seq` must be a finite integer,
    else the field is dropped with a warning; `durationMs` clamped to
    250–10,000.
  - Normalize `reflex`: each value must be `auto` / `on` / `off`, else
    that key is dropped.
- **`dto.ts`.** Context passes `notifications`, and event payloads pass
  `knock`.
- **`live-signals.ts`.** `ui:pointer` passes `knock` through (`:202-203`).
- **`mail:received`** per (2835)=a:
  - add it to the `types.ts` union and to `EVENT_PAYLOAD_KEYS` with `[]`
  - emit it from the update-path `fire`. That function builds one event
    per kind (`const updateEvent = event || lib.translateUpdateClassic(...)`,
    `dashboard-companion-state-machine.js:614-618`). `mail.recv` already
    translates to `messenger:unread`, so `translateUpdateClassic`
    (`live-signals.ts:75-84`) never runs for it, and a mapping added there
    would never fire. Instead, when `kind === "mail.recv"`, `fire` queues
    `mail:received` in addition to the translated `messenger:unread`.
    Stay within the file's 1,084 bytes of headroom, or move the extra
    queuing into a lib helper.
  - `classic-map.ts` keeps mapping `mail.recv` to `messenger:unread`
    unchanged
- **Mixer and validators.**
  - `mixer.ts:112` also lets `reflex` cues through for `mode === "add"`.
  - `validate.ts:275` and `companion_pack_clips_v2.go:337` accept reflex
    tracks on `blend:"add"` clips.
- **Host plumbing.**
  - `dashboard-companion-state-machine.js` `ctx()` adds `notifications: {
    autoCues: S.model?.manifest?.notifications?.auto_cues !== false,
    disabled }`. `disabled` holds the Group 1 preset IDs whose built-in cue
    scenario the merged scenario table marks `disabled: true`, computed
    once per pack load, not per tick.
  - It stores the normalized `breakout` / `reflex` on `S.mixerState`. No
    consumer yet.
- **Studio.** `sm-stage-driver.ts` carries `reflex` and `breakout` into
  the driver state, next to the existing `expression()` / `gaze()`.
- **Verification:**
  - TS tests: normalizer accept/drop cases, the additive-clip reflex pass
    in `mixer.ts`, payload allowlist, and the dto round trip
  - Go test: `companion_pack_clips_v2` accepts an additive clip with a
    reflex track
  - `node agents-plugin-tool/frontend/build.mjs --install`, then `npm
    --prefix agents-plugin-tool/frontend run verify`
  - on w5090: `go test ./internal/wsdashboard -run
    "TestCompanionPackClipsV2|TestCompanionStateMachine"`

### Result (d93894d76) - 2026-12-08

- Landed in `1676f79e9` (contract surfaces) and `d93894d76` (scenario
  fixtures, merged-table `ctx.notifications.disabled` checks).
- `MixerState.breakout` / `reflex`, `ui:pointer.knock`,
  `ctx.notifications` and `mail:received` exist end to end: `types.ts`,
  the `mixer-state.ts` normalizer (seq/mode/duration clamp, per-key reflex
  drop), `dto.ts`, `live-signals.ts`, the additive-clip reflex pass in
  `mixer.ts`, `validate.ts` plus the Go clip validator, host `ctx()`
  notifications computed once per pack load, `S.mixerState` storage, and
  the Studio stage driver. The default pack used none of them yet.
- Verification (w5090): frontend build; `npm run verify` 2418/2418, zero
  skips; `go vet` clean; targeted `go test -run
  "TestCompanionPackClipsV2|TestCompanionStateMachine" -skip Browser` pass
  (additive reflex validation, conformance, authority node wrapper, zero
  skips). The Stage/DefaultPackAuthority Chromium tests then failed only on
  the alert-history 503 fixture gap (bound in `e27e0c5bd`, `ec10849d1`).
- `git diff --check` clean; touched files LF-only and under 40,960 B.

### Phase 2: Expression, blink and eye authority ((2810)=b, (2812)=a, (2817)–(2819), (2824))

Depends on Phase 1.

- **Host face control off.**
  - `composeBeat`: a directed beat's expression applies only if
    `hasDirectedClip`. Under `update`, the face is the beat's expression,
    then `MixerState.expression`, then `idle`.
  - Delete the passive-table faces (`dashboard-companion-scenarios.js:13-26`).
    The `zzz` / `ponder` FX also leave the passive.
  - Delete the stage's posture-to-face selection.
  - Delete the co-lead and pose-beat `exprOverlay` and
    `setCoLeadOverlay`.
- **Vocabulary per (2818)**, plus the Go test updates:
  `companion_director_test.go:201,207,666`,
  `companion_pack_vrm_test.go:168`, `companion_cue_builtins_test.go:16`.
- **`VrmExpressionController`.** Implement (2819):
  - delete `BLINK_SUPPRESSED` and its export
  - delete the name-keyed blink gating in `update`
  - consume `MixerState.reflex` and the mixer's reflexes, additive
    included
  - delete `EYE_CLOSING_STATES` / `EYE_CLOSING_OVERLAYS` in
    `dashboard-companion-vrm-speech.js` and gate speech blink on the
    resolved blink
- **Eye actuator.**
  - Add `dashboard-companion-vrm-actuators.js` with `createEyeActuator`,
    built from `createEyeBehavior`.
  - Register it in `pages.go` before `dashboard-companion-vrm-avatar.js`.
  - The avatar steps one instance for every path, gated by the resolved
    `blink` / `saccade`.
  - Delete the co-lead eye step, `readingScan` and `thinkingCue`.
- **Body cues.** Delete them per (2824), including the Studio parameters.
- **Default pack.** Apply (2817): phase faces, plus `reflex.blink: "off"`
  with `idle_doze`. Apply (2826): the sleep `zzz` cadence and its despawn
  on waking.
- **Studio.** `dashboard-companion-rig-studio-preview.js`
  `expressions(amounts, reflexes)` applies the same merge as
  `MixerState.reflex`. Add an `sm-mixer-parity` case for `reflex`.
- **Verification:**
  - node test: under `update`, changing `S.posture.activity` never changes
    the face, blink or head pitch
  - node test: the merge table: clip `on` / `off` beats `MixerState`,
    `auto` defers, a clip `expr blink` overrides the pulse, and an
    additive overlay's reflex counts
  - node test: a clip-less directed beat's `expression` is ignored
  - Chromium: the default pack's sleep shows `idle_doze` with the eyes
    closed, no pulse, and the `zzz` spawn; on waking the face returns to
    `idle`
  - `sm-mixer-parity` green
  - Go tests on w5090: `go test ./internal/wsdashboard -run
    "TestCompanionDirector|TestCompanionPackVrm|TestCompanionCueBuiltins|TestCompanionPhone"`

### Result (84aea20e6) - 2026-12-08

- Landed in `f7fad6139` (director vocabulary per (2818)), `e27e0c5bd`
  (VRM browser fixture binds alert history), `5afd1c1d5` + `62c9de8d2`
  (passive faces, posture-to-face selection, co-lead/pose `exprOverlay`
  and expression-keyed body cues removed per (2810)=b / (2824)),
  `e0b267cc7` (`VrmExpressionController` merge per (2819), speech blink
  gated on the resolved blink, `createEyeActuator` in the new
  `dashboard-companion-vrm-actuators.js` registered in `pages.go`, co-lead
  eye step / `readingScan` / `thinkingCue` deleted, Studio reflex merge
  plus `sm-mixer-parity` case), and `f03626824` + `84aea20e6` (default
  pack phase faces per (2817), `idle_doze` with `reflex.blink: "off"`,
  sleep `zzz` cadence and wake despawn per (2826)).
- Verification (w5090): `npm run verify` 2419/2419, zero skips; `go vet`
  clean; `go test -run TestCompanion -skip Browser` 412 pass, with only the
  two db4dc22cb baseline failures (`TestCompanionDogfoodFixesNodeSuite`,
  `TestCompanionMotionPoseFeedbackContracts`, "signals is not defined",
  later resolved in Phase 4); Chromium Stage / Sandbox /
  DefaultPackAuthority 3/3, including sleep `idle_doze` with closed lids,
  zero blink pulse and the `zzz` spawn; reflex parity 15 cases.
- Decision: the avatar keeps `exprCtrl.setState(S.activeExpression)` on
  model load for face-renderer sync; the co-lead expression read was left
  for Phase 4 to delete.
- Missing harness dependencies were repaired in the test loaders, not
  hidden behind production guards.

### Phase 3: Declarative bleed, unified knock and pack-owned cues ((2726), (2728), (2811), (2820), (2821), (2825))

Depends on Phase 2's actuator module.

- **Breakout actuator.**
  - Add `createBreakoutActuator` to the actuator module.
  - The rig consumes `S.mixerState.breakout`, deduped by `seq`, with the
    viewport guards.
  - A directed resolvable-clip beat's `breakout` goes through the same
    entry. Under `update`, `command()` drops a clip-less one.
  - Move the `triggerBreakout` wiring out of `dashboard-companion-vrm.js`.
  - Key the desk lock off the declared `target`.
  - Under `update`, the imperative rail-alert bleed in `fire` is removed.
- **Default pack emission.** Cues, `breakout` and `reflex` follow the
  emission rules in (2821): handler-side pending spawns, and a
  `buildMixerState` key that covers the new fields. The additive knock
  overlay keeps the current steady base ((2820)).
- **Default pack bleed.** The pack declares `breakout: { mode: "bleed",
  target: "rail-alert", reason: "rail-alert", durationMs: 2600, seq }` on
  `lead:permission_wait`, alarm `alert:fired` and `lead:error`, whatever
  the brain phase. `clap_attention` stays.
- **Knock.**
  - `classifyKnock` goes into the actuator module, and `knockBody` uses it
    ((2820)).
  - Delete `triggerKnock` and the knock-recoil breakout.
  - The `ui:pointer` poke carries `knock`.
  - The default pack's `handlePointer` plays `knock.kind` per (2820).
- **Cues.**
  - `fire` skips `S.runner.cue` while `update` is active.
  - The default pack emits the four cue spawns per (2821).
  - `dashboard-companion-vrm-spawn.js`: extract the default-scale helper
    and use it on the `MixerState.spawns` path ((2821)).
  - Studio's `createStudioCuePreview` follows the same rule.
  - `optimize-prompt.md:17` is reworded.
- **Verification:**
  - node test: `classifyKnock` table; the POST kind equals the
    `ui:pointer.knock.kind` the pack receives; `wakeup_jolt` while
    `idle_doze` is declared, `annoyed_tap` on the 3rd tap
  - TS/Studio tests (`stage-cue-integration.test.ts`,
    `sm-spawn-preview.test.ts` updated):
    - cue spawns appear under `update`
    - they are suppressed by `auto_cues: false` and by a per-scenario
      `disabled: true`
    - a `mail.recv` produces `mail:received` and exactly one `mail_new`
      spawn, while a Brain messenger unread rise produces none
    - the host pass does not double-pop
  - node test: a Group 1 cue placed through `MixerState.spawns` gets the
    same default scale, anchor and TTL as the same cue through `pop()`
  - Chromium: an alarm alert produces `clap_attention` plus the bleed
    lean with the desk lock engaged; a hidden rail produces no lean; a
    replayed `seq` produces no second lean
  - Go tests on w5090: the targeted `TestCompanion` stage browser tests
    that cover knock and alert

### Result (625dadb0a) - 2026-12-08

- Landed in `3551e2baf` (breakout actuator), `e5a98386c` + `30cea0a23`
  (unified knock) and `625dadb0a` (pack-owned cues).
- `createBreakoutActuator` lives in the actuator module. The rig consumes
  `S.mixerState.breakout` deduped by `seq` behind the viewport guards; a
  resolvable-clip directed beat's `breakout` enters the same path, and a
  clip-less one is dropped under `update`. The `triggerBreakout` wiring
  left `dashboard-companion-vrm.js` (39,957 → 38,980 B), the desk lock keys
  off `target`, and the imperative rail-alert bleed no longer runs under
  `update`. The dynamic scissor, roam root projection and bleed expansion
  stay available without the co-lead. The default pack declares the
  `rail-alert` bleed (`durationMs` 2600) on `lead:permission_wait`, alarm
  `alert:fired` and `lead:error`.
- `classifyKnock` lives in the actuator module and `knockBody` uses it;
  `triggerKnock` and the knock-recoil breakout are gone; `ui:pointer`
  carries `knock`, and the default pack's `handlePointer` plays
  `knock.kind`. Stage-owned tap history resets on model replacement.
- The default pack emits `mail_new` / `mail_sent` / `agent_spawn` /
  `agent_done` as `MixerState.spawns` particles at `laptop#top` (TTL
  1200 ms) from handler-side pending cues, honoring `ctx.notifications`.
  The host cue pass is skipped while `update` is active, `defaultScale()`
  in `dashboard-companion-vrm-spawn.js` serves both `accept()` and `pop()`,
  Studio's `createStudioCuePreview` follows the same gate, and
  `optimize-prompt.md:17` is reworded.
- Verification (w5090): `npm run verify` 2420 → 2422, zero skips; `go
  vet` clean; targeted non-browser `TestCompanion` 415 pass plus the two
  baseline failures; Chromium Stage / Sandbox / DefaultPackAuthority and
  the four knock/alert/cue tests pass; the BodyClick knock assertions pass
  for VRM1 and VRM0.
- Decisions:
  - Narrow internal extension: per-effector `desk_reach` / keyboard
    ownership flows from the clip-rig host arm into `afterPose`, so the
    post-lean desk lock re-pins desk-IK effectors and yields to full masks
    or other arm IK. The default idle and clap clips own both arms, so
    otherwise no lock engages. Rejected: applying the lean before clip IK,
    which contradicts (2825). No Clip V2 schema, asset or `MixerState`
    change.
  - The alarm clap's post-clip tail can be five rendered frames, so the
    Chromium lock proof samples the `lead:error` head shake over a desk
    base. Duration padding was rejected.
  - Mixer spawns follow the existing spawn contract and despawn when the
    base layer changes, so a cue can end before 1200 ms; `pop()` cues live
    their full TTL (minor, accepted).
  - `frontend-companion.test.js` (pre-existing oversize) shrank
    67,450 → 66,636 B.

### Phase 4: Retire legacy co-lead behavior and `S.dozing` ((2725)=a, (2822), (2823))

Depends on Phase 3.

- **Route.** Add `GET /api/companion/default-pack/state-machine`
  (`companion_state_machine_routes.go`) with a Go test.
- **Stage.** Every fallback path runs the default script per (2823):
  - legacy contract (`wrapRunner`)
  - `onDiagnostic` fallback / runtime `{ fallback: true }`, per (2830)=a.
    `onMixerState` with `state.fallback` lazily creates a second sandbox
    host that loads the default script and receives the same queued
    events, and the rig follows its `MixerState`. The pack's next
    non-fallback state disposes it and the rig follows the pack again.
    There is at most one fallback sandbox; it is disposed on pack switch
    or stop. Each authority switch resets or re-keys the `seq` dedupe
    ((2830)=a).
  - load failure
  - a non-`eligible` pack, whose declared `stateMachine` is missing or
    never loaded
  - `prefersBuiltin`

  Delete the classic-runner choreography that only those paths reached.
- **Delete:**
  - co-lead activity weights and `classifyActivity` (the neutral
    `computeCoLeadTargets` stays)
  - phone modes, browse, `triggerGesture` phone modes, `setPhoneState`,
    and the forced override beats
  - the merong and roam breakouts, and the session-switch dizzy
  - phone-arm IK and ghost-palm sync
  - avatar-level keyboard reach

  `C.triggerGesture` callers already tolerate `false`
  (`dashboard-companion-reflex.js:126-127`).
- **Shrink `dashboard-companion-vrm-colead.js`** to props, laptop
  accent/seed and swap. Delete or merge `dashboard-companion-vrm-colead-frame.js`
  and `dashboard-companion-vrm-colead-state.js` to what that needs. Update
  `pages.go:210-212` and `asset_source_test.go`.
- **Idle and FPS per (2822).**
- **Cue pass.** Delete the host `S.runner.cue` pass and its `fire` call
  per (2821). The built-in cue scenario entries stay in
  `dashboard-companion-builtins.js` as director vocabulary
  (`companion_cue_builtins_test.go:16`).
- **Tests.** Update or delete the 27 `frontend-companion-*.test.js` files
  that reference co-lead case-insensitively (8 contain literal `coLead`;
  `rg -il colead agents-plugin-tool/internal/wsdashboard --glob "frontend-companion-*.test.js"`): delete the behavior assertions, keep props and
  swap. Rewrite `frontend-companion-update-swap.test.js` and
  `frontend-companion-live-mixer.test.js` against the reduced module.
- **Manuals.** Update `companion-pet-rigging.md`,
  `companion-spawn-stickers.md`, and row 41 of `release-compatibility.md`.
- **Verification:**
  - Chromium per contract: a v3 pack with `base`; a v3 base-omitting pack
    (static sentinel, no co-lead weights); a legacy `onEvent` pack and a
    pack with a declared but missing `stateMachine` (both run the default
    conductor and show its faces and bleed); `{ fallback: true }`, where
    the default conductor drives the rig while the pack keeps receiving
    events, then the pack's next state disposes the fallback sandbox and
    retakes the rig (2830)=a; the built-in preference
  - `rg -n "coLead\.(triggerKnock|triggerGesture|setPhoneState|triggerBreakout)|S\.dozing|BLINK_SUPPRESSED|EYE_CLOSING_STATES|classifyActivity|readingScan|thinkingCue" agents-plugin-tool/internal/wsdashboard/assets`
    finds nothing outside `assets/generated/`
  - `npm --prefix agents-plugin-tool/frontend run verify`
  - on w5090: `D:/sys_lock.sh remote w5090 parallel-run <who> <min> --sync '<wt>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wsdashboard -run "TestCompanion"'`
  - `git diff --check` clean, and every touched file under 40,960 bytes
    and LF-only

### Result (4a12f6ad0) - 2026-12-08

- Route and fallback: `e65bd7dd0` + `093291486`. `GET
  /api/companion/default-pack/state-machine` (Go route plus test). The host
  runs the default conductor for legacy-contract packs, load or fetch
  failure, a non-`eligible` pack and `prefersBuiltin`. A runtime `{
  fallback: true }` lazily creates one second sandbox that receives the same
  events and drives the rig until the pack's next non-fallback state
  disposes it; it is also disposed on switch, detach and stop. Every
  authority switch resets the `spawns` / `breakout` seq dedupe. Status:
  legacy `active`, failures `fallback`, missing `none`, built-in
  `builtin`. If the default conductor itself fails, the static sentinel
  shows and fallback is reported once. Input helpers moved to the new
  `dashboard-companion-state-machine-input.js` (host 32,684 B); 18 legacy
  wrapper tests were deleted with the legacy intent path.
- Co-lead retirement: `637f433ce`, `8b9c3e528`, `7cd813505`, `405601041`.
  `dashboard-companion-vrm-colead.js` keeps props, laptop accent/seed and
  swap (35,299 → 6,494 B); `-colead-frame.js` and `-colead-state.js` are
  deleted. Activity weights, `classifyActivity`, phone modes, browse,
  merong/roam triggers, session-switch dizzy, phone-arm IK, ghost-palm sync
  and avatar keyboard reach are gone. The rig owns breakout stepping, and
  the phone shows through Clip V2 show tracks. The FPS tier uses effective
  activity: breakout, then active (one-shot clip overlay, laptop swap, knock
  FX, speech), then idle. A declared-v1 preload default-kind bug in
  `dashboard-companion-clip-v2.js` was fixed.
- `S.dozing` and classic choreography: `2551b915a`, `632d488c0`,
  `4aca21d14`, `07b07df0c`, `ec10849d1`, `b0827bbf3`, `a788f9d7a`. Gone:
  host doze, the host `S.runner.cue` pass and its `fire` call, classic
  scenario fire/inject arbitration, passive/doze composition, the classic
  reflex phone leases, and the imperative rail-alert breakout call. The
  45 s `ui:idle` cadence, priority-62 directed holds and
  `directedCommand` / `runner.direct` remain.
- Docs: `98ecf8901` + `f1051e521` update `companion-pet-rigging.md`,
  `companion-spawn-stickers.md` and row 41 of `release-compatibility.md`.
- Review (lite, one pass): no Critical. Owner verdict PASS:
  `createBreakoutActuator`, `createBreakoutController`, `MixerState.breakout`,
  `applyBreakoutTransition` and `projectRootsToViewportRect` remain wired,
  and a roam test asserts root projection without the co-lead. The one
  Important finding was fixed in `f075714c5` + `4a12f6ad0`: Studio previews
  now consume `MixerState.breakout` as a pose lean (no dashboard viewport),
  covered by a behavioral regression in `TestFrontendCompanionAuthorityContracts`.
  The noted trailing whitespace was fixed in `8fa013457`, and `9164da9ac`
  keeps the oversized rail-dock fixture below its baseline size.
- Verification (w5090):
  - frontend build; `npm run verify` 2396/2396, zero skips; `go vet` clean
  - targeted `TestCompanion` non-browser: 425 tests plus 667 subtests,
    zero failures or skips; authority suites 49/49
  - full `./internal/wsdashboard -skip Browser`: 3074 pass, 3 fail, 11
    skips. The failures are identical at db4dc22cb (shell-host 41,180 B
    size contract, `railToast` and `shOn` harness bindings). The skips are
    opt-in or platform gates unrelated to the companion.
  - full companion Chromium: 42 tests, 30 pass, 12 fail, 0 skip. Bounded
    reruns then passed Speech and MessengerLevel (fixture reset), and
    RailDock and RigStudioBrowser after the follow-ups.
  - retired-symbol `rg` and the shipped stem/decision-ID `rg` are empty;
    `git diff --check db4dc22cb..HEAD` is clean; no file crossed
    40,960 B, and oversized tests only shrank.
- Decisions:
  - Studio's `scenarioRunner.cue` / `createStudioCuePreview` stay for the
    non-update Studio preview (the built-in engine or a legacy script). The
    host pass alone was deleted.
  - An inert `runner.fire` stays as the attachment bootstrap transport. It
    cannot start choreography.
  - The Studio breakout preview applies the pose lean only. Viewport
    expansion and roam translation stay dashboard-only.
- Residual Chromium failures, pre-existing at db4dc22cb with evidence:
  - RemoteToggle: `brain-b` ≠ `brain-c`
  - RigStudio4Pane: reload banner
  - StageWindow: inertia
  - StateMachineStudio: the 'no script, no engine' assertion; now `loading`
    or `active` versus undefined
  - VrmBadge: wearer-left X
  - VrmStep4Phase1: resize target
  - SettingsVrmAndTheme: `/api/companion/brain` 404, missing fixture
- Other residuals:
  - Settings `:94`: timing residual. The post-timeout DOM shows the
    correct hover state; startup took 9.60 s versus 6.77 s at db4, and db4
    fails later at `:133`.
  - Scene: environment residual. The VRM0/1 bleed/roam/docked summaries
    printed, then the capture hit the deadline or
    `/api/ext/chat/events` ERR_ABORTED.
  - RigStudioLayout 409: unresolved. It passes at db4dc22cb and 093291486
    and fails from 405601041; no production diff explains it, and the
    initiator is unproven.


## Resolution (2026-12-08)

All four phases landed: pack-owned faces/reflex/breakout/knock/cues, default conductor across fallback paths, co-lead behavior and S.dozing retired with the breakout foundation preserved.
