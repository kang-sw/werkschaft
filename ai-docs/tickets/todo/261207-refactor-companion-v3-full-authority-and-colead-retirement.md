---
title: "컴패니언 v3 스테이트 머신 완전 이관 · bleed/posture API 통합 및 구 coLead 행동기 퇴역 로드맵"
related:
  261207-bug-companion-state-machine-single-authority-and-transitions: "prerequisite: gates (does not delete) legacy `S.coLead` choreography, every breakout including the `ask.open` / `session.error` bleed, and the 45 s doze timer while the script owns the base ((2714)=b, (2715)); its (2723)=a sends the declarative replacement and the code deletion here"
  261206-feat-companion-clip-mark-animnotify-spawn: "prerequisite: `clip:mark` delivery, `MixerState.spawns` rendering, the built-in presets ((2532)) that bring back `zzz` and other FX the doze/posture passive draws today, and the stage `pop()` entry"
  261206-feat-companion-body-asset-director-and-pop-command: "prerequisite: Clip V2 catalog, directed `clip`/`section`/`overlay` as the base over the script base ((2587), (2594)), and the legacy `breakout` / `breakout_target` director vocabulary this ticket must route through the declarative surface"
  261206-feat-companion-animgraph-montage-declarative-mixer: "(.done) declarative `update` conductor, `MixerState`, Omitted fields and (2535) single behavior authority that this roadmap completes"
  261201-research-companion-sandbox-state-machine-and-optimize-skill: "sandbox state-machine research; pack contract and Worker budgets any new `MixerState` field must respect"
  261127-refactor-split-oversized-multi-responsibility-files: "the actuator extraction here also brings `dashboard-companion-vrm.js` back under the 40,960-byte guard"
---

# Companion v3 state machine: full authority, declarative bleed/posture API, and legacy co-lead retirement

## Background

The declarative `update` conductor (`.done/261206-feat-companion-animgraph-montage-declarative-mixer.md`,
(2535)) gives a pack script sole behavior authority while it exports
`update`. The prerequisite bug ticket
`261207-bug-companion-state-machine-single-authority-and-transitions`
enforces that authority by **gating** the host's leftover choreography while
the script owns the base ((2714)=b, (2715)). It deliberately deletes nothing,
and it leaves three gaps that (2723)=a assigns to this roadmap:

1. While a script owns the base, the `bleed` lean on `ask.open` /
   `session.error` simply stops. Nothing declarative replaces it.
2. The host posture still drives expression, blink suppression and
   expression-keyed head cues over script-owned clips.
3. The legacy `S.coLead` behavioral choreography and the `S.dozing` timer
   stay in the tree. They are dead under a script base but still run for
   packs that omit `base`, for legacy `onEvent` / `tick` packs, and for
   `{ fallback: true }` built-ins.

Paths are relative to `agents-plugin-tool/internal/wsdashboard/assets/`
unless they start with `agents-plugin-tool/` or `ai-docs/`. Coordinates are
evidence at `1d48476e0`. The prerequisite ticket edits several of these
files, so find edit targets by the named function or symbol and re-cite them
when this ticket is promoted.

### 1. The `bleed` breakout is imperative host choreography

- `fire` starts the rail-alert bleed on `ask.open` / `session.error`:
  `S.rig?.triggerBreakout?.("bleed", { reason: "rail-alert", target: "rail-alert", duration: 2.6 })`
  (`dashboard-companion-stage-signals.js:529-530`).
- Directed Puppeteer beats start a breakout too
  (`dashboard-companion-stage-signals.js:493-499`, normalized from
  `command.breakout` / `breakout_target` in `dashboard-companion-scenarios.js:306-311`).
- The co-lead starts its own breakouts:
  - knock-recoil from `triggerKnock` (`dashboard-companion-vrm-colead.js:547`)
  - the merong lean from `triggerGesture` (`:581-583`) and `setPhoneState` (`:632`)
  - beat-driven breakouts from `setCoLeadBeat` (`:505`)
  - idle prop-fetch roam (`dashboard-companion-vrm-motion.js:451`), allowed by
    `allowIdleRoam` (`dashboard-companion-vrm-colead-frame.js:285-287`)
- Every caller funnels into the rig entry `triggerBreakout`
  (`dashboard-companion-vrm.js:770-791`), then into the co-lead
  `triggerBreakout` / `abortBreakout` (`dashboard-companion-vrm-colead.js:597-612`)
  and the motion controller's `triggerBleed` / `triggerRoam`
  (`dashboard-companion-vrm-motion.js:323`, `:385`, `:397`).
- `MixerState` has no breakout field: `{ base?, overlays?, gaze?, expression?, spawns?, nextTickMs? }`
  (`agents-plugin-tool/frontend/src/lib/companion-state-machine/types.ts:44-51`).
  The update event union already carries the triggers a pack would need:
  `alert:fired`, `lead:permission_wait`, `lead:error`,
  `rail:other_session`, and `ui:pointer` `poke`
  (`types.ts:195-222`). It has no event for a specific
  rail row's `ask.open` / `session.error`.
- The rail-alert desk lock is keyed to the breakout reason string, not to
  an actuator input: `br?.reason === "rail-alert"`
  (`dashboard-companion-vrm-avatar.js:653-662`).

### 2. Host posture overlaps script-owned expression

- Passive beats map the posture activity to an expression: `doze →
  idle_doze`, `replying` / `tool` / `permission → focused`, `error → cry`
  (`dashboard-companion-scenarios.js:13-26`). The stage selects them from
  `S.posture.activity` (`dashboard-companion-stage.js:740`).
- `BLINK_SUPPRESSED` is a host set of expression names that disables
  auto-blink (`dashboard-companion-vrm-expr.js:45`, applied at `:245-246`).
  The co-lead overlay modes (`sleepy`, `dizzy*`, knock, `phone-buzz`,
  `phone-facedown-merong`, `yawn`) add explicit blink overrides (`:236-243`).
  The only clip-side control is a reflex lookup:
  `this.clipReflexes?.get("blink")` (`:244`).
- Expression-keyed body cues run in the host:
  - `headPitchCue` for `idle_doze` / `cry` / `half_lid` / `oo` / `focused`
    (`dashboard-companion-vrm-avatar.js:575-578`)
  - `gazeScale` and the `focused` stand factor on the non-co-lead path
    (`:623-627`)
- Script expression ownership is one boolean,
  `scriptOwnsExpr = !!(S.mixerState && !directedBeat && S.mixerState.expression)`
  (`dashboard-companion-vrm-avatar.js:582`). When it holds, the host drops
  only the co-lead expression overlay (`:619`). Blink suppression and head
  cues still follow the host's `S.activeExpression`.
- Clip V2 already has the tracks a script needs:
  - `expr` cues: `{ kind: "expr", name, amount }`
    (`agents-plugin-tool/frontend/src/lib/companion-clip-v2/track.ts:45`, `:220-222`)
  - `reflex` cues for `blink` / `saccade` / `lipsync` / `spring` with
    `auto` / `on` / `off` (`track.ts:46`, `:224`; validated at
    `agents-plugin-tool/frontend/src/lib/companion-clip-v2/validate.ts:152-156`)
- After the prerequisite ticket, the default pack declares `expression`
  only while asleep ((2716)). Otherwise posture-derived `focused` / `cry`
  still applies (Omitted fields, (2715)).

### 3. Legacy co-lead choreography and the doze timer

The prerequisite ticket gates these behind `scriptOwnsBase`. They remain
live for the base-omitting, legacy and fallback paths:

- **Activity weights:**
  - `classifyActivity` (`dashboard-companion-vrm-pose.js:202-232`)
  - the damped typing / glance / sleepy / reaction / working / dizzy /
    phone / knock-jolt / annoyed weights
    (`dashboard-companion-vrm-colead.js:250-277`)
- **Phone modes:**
  - idle browse (`dashboard-companion-vrm-colead.js:122-142`; `enterBrowse` /
    `stepBrowse` in `dashboard-companion-vrm-colead-state.js:176-235`)
  - `triggerGesture` phone modes (`dashboard-companion-vrm-colead.js:571-590`)
  - `setPhoneState` snapshot modes (`:614-635`)
  - forced override beats (`:196-242`)
- **Knock:** recoil and classification in `triggerKnock` (`:534-561`). It
  returns `wakeup_jolt` / `annoyed_tap` / `knock_startle`, and `knockBody`
  sends that kind in `POST /api/companion/knock`
  (`dashboard-companion-stage-signals.js:253-282`). The `sleepy` input
  reads `S.dozing`, `S.beat?.expression === "idle_doze"`, and co-lead
  `sleepy` (`:255-256`).
- **Idle roam:** `allowIdleRoam` (`dashboard-companion-vrm-colead-frame.js:285-287`)
  and the prop-fetch roam (`dashboard-companion-vrm-motion.js:451`).
- **Doze:**
  - `S.dozing` initial state (`dashboard-companion-stage.js:262`)
  - the 45 s `idle.long` timer (`:733-734`)
  - the doze predicate and `beats.doze` passive (`:739-740`)
  - the `sessionInactive` mask (`:777`)
  - `phoneWake`'s `dozeWakeUntil` refresh
    (`dashboard-companion-stage-signals.js:246-251`)
- **Co-lead stage readers:**
  - `breakoutActive` / `phoneMode` / `coActive` / `phoneBusy` drive the
    VRM frame-rate tiers and `awayDoze`
    (`dashboard-companion-stage.js:699-718`)
  - the rig wiring calls into `S.coLead` throughout
    (`dashboard-companion-vrm.js:218-220`, `:292-506`, `:553`, `:673`, `:705-796`, `:889`)

### 4. Physical actuators are interleaved with behavior

The pure procedural layers that (2714) keeps are not a separate module.
They live inside the same per-frame `afterPose` closure as the behavior
gates (`dashboard-companion-vrm-avatar.js:644-664`), plus the rig's
palm-sync path:

- desk keyboard reach: `keyboardReach?.apply(S.coLead, avatarSinkY, coState.keyboardW, allowArm)` (`:650-652`)
- the rail-alert desk lock: `C.vrmDeskMotion?.createDeskArmLock` (`:653-662`)
- phone-arm IK: `S.coLead?.applyArmIK?.(S.vrm, THREE, dt)` (`:663-664`), implemented in
  `dashboard-companion-vrm-phone-tap.js` and exposed at
  `dashboard-companion-vrm-colead.js:65-66`
- ghost-phone palm sync: `S.coLead?.syncPhoneToHand?.(S.palmSampler)`
  (`dashboard-companion-vrm.js:330`, `:392-413`), implemented at
  `dashboard-companion-vrm-colead.js:61-64`
- the knock input and its FX ring, label and POST: `knockBody` /
  `spawnKnockFx` (`dashboard-companion-stage-signals.js:253-319`)

Every actuator reads co-lead weights such as `keyboardW`, `phoneHoldW` and
`breakout.env` that the behavior code computes. So deleting the behavior
code today would also delete the actuators' inputs.

## Decisions

These are inherited, already-confirmed constraints. They are not open here.

- **(2535) single behavior authority**
  (`.done/261206-feat-companion-animgraph-montage-declarative-mixer.md`): while
  a script exports `update`, the host applies no out-of-band behavior
  override. Every phase here must narrow host behavior and never widen it.
- **(2714)=b gate set** (prerequisite ticket): suppressed under a
  script-owned base:
  - co-lead activity weights
  - phone modes, idle browse and `triggerGesture`
  - idle roam
  - the ghost-phone sync
  - every breakout, including the `ask.open` / `session.error` bleed

  Kept: desk reach, the rail-alert desk lock, phone-arm IK, and the knock
  FX/label/POST.
- **(2715) doze timer off under a script base; (2716) the default pack
  declares `idle_doze` only while asleep** (prerequisite ticket).
- **(2723)=a**: the declarative bleed/posture API and the deletion of the
  legacy `S.coLead` choreography belong to this separate `todo/` roadmap. The
  prerequisite ticket only gates.
- **Omitted fields** (montage ticket): an omitted `base` / `gaze` /
  `expression` falls to the host passive, and `base: null` means procedural
  neutral. Any retirement that changes what an omitted field means is a
  contract change and goes through (2725).
- **`policy.cosmetic-avatar-max-t1` ((2518))**
  (`ai-docs/manuals/release-compatibility.md:212-221`): purely cosmetic
  companion presentation changes cap at T1. They must not crash the daemon
  or corrupt core stores.

## Constraints

- Convention: ai-docs/manuals/frontend-typescript.md. TypeScript under
  `agents-plugin-tool/frontend/src/lib/` builds through the frontend pipeline.
  Never hand-edit `assets/generated/`.
- Convention: ai-docs/manuals/performance.md. No per-frame allocation and no
  redundant `setState` on the render path. No file operation is added.
- Convention: ai-docs/manuals/testing.md. Tests are event-driven with bounded
  waits.
- Convention: ai-docs/manuals/release-compatibility.md. Any new `MixerState`
  field or event kind needs a row 41 amendment with its tier and evidence
  (row 41 at `ai-docs/manuals/release-compatibility.md:147`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md. The default pack
  and `ai-docs/manuals/companion-pet-rigging.md` ship downstream, so they
  carry no ticket stems or decision IDs.
- Convention: ai-docs/manuals/companion-pet-rigging.md. The "Declarative
  conductor and shared layered mixer" section (`:288-315`) and the Runtime
  Playback note on procedural breakout/blink layers (`:142`) must be
  updated by every phase that changes them.
- **Source size and line endings.** Every hand-written source file stays
  strictly under 40,960 bytes and LF-only. Never edit `.gitattributes`.
  Raw blob bytes at `1d48476e0`, before the prerequisite ticket lands:

  | File | Bytes | Headroom | Note |
  |---|---:|---:|---|
  | `dashboard-companion-vrm.js` | 40,997 | -37 | already over the limit; any edit must shrink it, and Phase 1 moves the palm-sync and breakout wiring out |
  | `dashboard-companion-stage.js` | 40,942 | 18 | net size ≤ 0 per edit; Phase 4 deletes the doze block |
  | `dashboard-companion-vrm-avatar.js` | 37,408 | 3,552 | Phase 1 moves the actuator calls out of `afterPose` |
  | `dashboard-companion-stage-signals.js` | 36,975 | 3,985 | bleed trigger and knock classification |
  | `dashboard-companion-state-machine.js` | 36,772 | 4,188 | new `MixerState` field plumbing |
  | `dashboard-companion-vrm-colead.js` | 33,434 | 7,526 | Phase 4 retirement target |
  | `companion/default-pack/state-machine.js` | 32,110 | 8,850 | Phase 2/3 declarations |
  | `dashboard-companion-vrm-pose.js` | 25,091 | 15,869 | `classifyActivity` |
  | `dashboard-companion-vrm-motion.js` | 24,535 | 16,425 | breakout controller stays as an actuator |
  | `dashboard-companion-vrm-expr.js` | 22,784 | 18,176 | `BLINK_SUPPRESSED` |
  | `dashboard-companion-vrm-colead-frame.js` | 21,018 | 19,942 | roam gate |
  | `dashboard-companion-vrm-colead-state.js` | 17,000 | 23,960 | browse |

  Re-measure on promotion: the prerequisite ticket changes several of these.
- **Rig Studio parity.** The Studio simulator runs the default pack on the
  shared layered mixer (`frontend/src/lib/companion-rig-studio-author/sm-*.ts`).
  Any new `MixerState` field must render the same way, or degrade
  documentedly, in Studio, and `sm-mixer-parity` / `sm-playback` stay green.
- **Untouched by this roadmap:**
  - the Go brain route
  - `POST /api/companion/knock`'s request schema
  - the Puppeteer hold and `phone_putdown` in the reflex
  - the laptop-swap pending/commit path (`setUpdatePathActive`,
    `commitLaptopSwap`)

## Open Decision Queue

Last ID: (2729)

- (2725) [open] [policy] What happens to packs that omit `base`, legacy
  `onEvent` / `tick` packs, and `{ fallback: true }` built-ins when the
  legacy `S.coLead` choreography and `S.dozing` retire, and at what
  compatibility tier?
  - Context: Omitted fields hand the base to the host passive, today's
    sentinel plus co-lead choreography. Legacy packs and the fallback path
    have no other behavior source. Deleting the code without a replacement
    changes what those packs render.
  - a) **(Recommended)** Replace, then delete. Ship a built-in default
    conductor: the bundled default pack's `update`, run by the host for
    legacy, fallback and base-omitting packs, with their own clips resolved
    through the existing sentinel selection. Then delete the co-lead
    choreography. This is a visible behavior change for those packs, so
    it is T1 display-degraded under `policy.cosmetic-avatar-max-t1`. No
    store or contract shape changes.
  - b) Freeze the legacy code behind one module (`vrm-colead-legacy`),
    loaded only on those three paths, and retire it from the v3 path only.
    T0 for every pack, but the legacy code and its size cost stay
    indefinitely.
  - c) Deprecate with an announced timeline, then make omitted `base`
    behave like `base: null` (procedural neutral). This breaks the
    Omitted-fields contract: at least T1 under the cosmetic policy, with a
    real behavior regression for third-party packs.
- (2726) [open] [technical] What is the shape of the declarative `bleed` /
  breakout surface for `update` scripts?
  - a) **(Recommended)** An additive optional
    `MixerState.breakout?: { mode: "bleed" | "roam" | "docked", target?, reason?, durationMs?, seq }`.
    It is deduped by `seq` like `spawns`, and the host maps it onto the
    existing breakout controller. An older host ignores the unknown field
    (T1 display-degraded: no lean). The rail-alert desk lock keys off the
    declared `target`.
  - b) A Clip V2 cue (e.g. a `breakout` opcode or a reserved `clip:mark`
    name) so a clip carries its own lean timing. This changes the Clip V2
    schema and both validators (T1 for older validators that reject the
    clip).
  - c) A reserved overlay clip ID (e.g. `std:breakout/bleed`) that the host
    intercepts. No schema change, but it overloads overlay identity with
    viewport behavior.
- (2727) [open] [policy] When and how does host `S.posture` expression and
  blink suppression stop applying under `update`?
  - a) **(Recommended)** Script-complete default pack, host fallback kept.
    - The default pack declares `expression` for every lead phase
      (`focused` / `cry` / `idle` / `idle_doze`).
    - Clip V2 `reflex blink` declares blink suppression, and host
      `BLINK_SUPPRESSED` and the expression-keyed head cues apply only when
      `expression` is omitted.
    - Omitted fields keep their meaning (T0).
  - b) Turn host posture expression off for every `update` pack in one
    cutover, so an omitted `expression` means `idle`. Third-party packs
    lose agent-state faces (T1, Omitted-fields contract change).
  - c) Make host posture expression an additive weighted overlay under the
    script expression. This removes the overlap only partially and adds a
    second expression mixing rule.
- (2728) [open] [technical] Under v3, how does a directed Puppeteer
  `breakout` (`dashboard-companion-scenarios.js:306-311`) relate to the
  script's breakout?
  - a) **(Recommended)** Keep the (2714)/(2719) predicate: only a directed
    beat with a resolvable clip owns the base and may start a breakout. Its
    breakout goes through the same declarative pipe as (2726), so one code
    path drives the breakout controller.
  - b) Deliver directed breakouts to the script as a new event kind and
    let the script decide. This adds to the event union, and older packs
    ignore it.
  - c) Drop director `breakout` while `update` is active. The body-asset
    director keeps it only as legacy vocabulary (`(2587)`).
- (2729) [open] [technical] Where does knock classification live once
  co-lead state and `S.dozing` retire?
  - Context: `triggerKnock` picks `wakeup_jolt` / `annoyed_tap` /
    `knock_startle` from co-lead sleepiness and a 3-knock window
    (`dashboard-companion-vrm-colead.js:534-561`). The `kind` reaches the
    daemon through `POST /api/companion/knock`.
  - a) **(Recommended)** A pure host classifier in the actuator module.
    Its sleep input is the effective expression (`idle_doze`, whether
    script-declared or passive), not co-lead or `S.dozing` state. The POST
    schema stays unchanged (T0).
  - b) The script owns the reaction and classification. The host reports
    `ui:pointer poke` only and POSTs a kind the script returns. This needs a
    new return field and a round trip within the knock latency budget.
  - c) Under v3, always POST `knock_startle`. Simple, but it loses the
    wake/annoyed signal the Brain receives today.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | stage, stage-signals, state-machine, vrm, vrm-avatar, vrm-colead*, vrm-pose, vrm-motion, vrm-expr, scenarios, default pack, `types.ts`, mixer/Studio TS, two manuals |
| scope.surface | cross-module | pack contract (`MixerState`), stage host, VRM rig, Studio simulator |
| scope.new_public_symbol | yes | new actuator module entry and (per (2726)) a `MixerState` field |
| scope.new_type_contract | yes | additive `MixerState` field (2726); actuator input record (Phase 1) |
| scope.test_surface | new-files | new node tests for the actuator module and retirement paths; TS tests for the new field |
| complexity.reuse_points | confirmed | `createBreakoutController`, `createDeskArmLock`, `keyboardReach`, phone-tap IK, Clip V2 `expr` / `reflex` tracks, `spawns` seq dedupe |
| complexity.side_effect_risk | high | deletes behavior that legacy, fallback and base-omitting packs render today |
| risk.correctness | high | actuator inputs currently derived from the behavior code being deleted |
| risk.fit | high | `dashboard-companion-vrm.js` already over 40,960 bytes, `dashboard-companion-stage.js` has 18 bytes of headroom |
| risk.test | high | needs unit, TS mixer, Studio parity and Chromium coverage across three pack contracts |
| risk.security_or_contract | moderate | pack-facing `MixerState` / Omitted-fields contract; T1 cap under the cosmetic policy |

## Phases

Promotion to `ready/` requires the prerequisite ticket landed and
(2725)–(2729) settled. The clip-mark and body-asset-director tickets must
land before Phase 2.

### Phase 1: Extract the pure actuator module (behavior-preserving)

Goal: every procedural physical layer kept by (2714) is driven by an
explicit input record, not by co-lead behavior state. Rendering is
unchanged for every pack contract.

- New module (e.g. `dashboard-companion-vrm-actuators.js`) owning:
  - desk reach
  - the desk arm lock
  - phone-arm IK
  - ghost-phone palm sync
  - the breakout controller's viewport application
  - the knock input, FX ring, label and POST

  Each actuator reads an input record such as `{ keyboardW, deskLockW,
  phoneHoldW, phoneGazeW, breakout: { mode, target, env } }`. Legacy
  co-lead and v3 both produce that record.
- Replace the `br?.reason === "rail-alert"` coupling
  (`dashboard-companion-vrm-avatar.js:653-656`) with an explicit
  `deskLockW` / breakout `target` input.
- Move the palm-sync and `triggerBreakout` wiring out of
  `dashboard-companion-vrm.js` (`:325-336`, `:392-413`, `:770-798`) so the
  file drops below 40,960 bytes.
- Knock classification per (2729).
- Verification:
  - node tests drive the actuator module with synthetic input records
  - the existing co-lead and stage browser tests stay green, with no
    visual diff on the default pack, a base-omitting pack, and a legacy
    pack
  - every touched file is under 40,960 bytes and LF-only

### Phase 2: Declarative `bleed` / breakout output

Depends on Phase 1's input record.

- Add the (2726) surface end-to-end:
  - `types.ts` and the Worker DTO / normalizer
  - `dashboard-companion-state-machine.js` plumbing into the actuator
    input record
  - Studio simulator rendering or a documented no-op
- The default pack declares the bleed on the triggers it already reads:
  `alert:fired`, `lead:permission_wait`, `lead:error`. If per-row
  `ask.open` / `session.error` parity is required, add an event kind as an
  additive union member.
- Route directed breakouts per (2728). Coordinate with:
  - the body-asset director's `breakout` vocabulary
  - clip-mark `spawns`, so a bleed can carry a sticker or particle at a mark
- Under a script-owned base, the imperative `fire` bleed
  (`dashboard-companion-stage-signals.js:529-530`) stays gated, as
  (2714) already does.
- Verification:
  - TS tests for normalization and `seq` dedupe
  - a Chromium test: the default pack leans on an alert and the desk lock
    engages through the declared target
  - an older-host replay of a pack that emits the field is ignored without
    error
  - a release-compatibility row 41 amendment

### Phase 3: Expression and blink migration off host posture

Depends on Phase 1. It may run in parallel with Phase 2.

- Per (2727):
  - the default pack declares `expression` for every lead phase
  - blink suppression and the head-pitch / gaze-scale cues come from
    declared expression metadata or Clip V2 `reflex blink` / `expr` cues
  - `BLINK_SUPPRESSED` (`dashboard-companion-vrm-expr.js:45`) and the
    expression-keyed cues (`dashboard-companion-vrm-avatar.js:575-578`,
    `:623-627`) apply only on the host-passive path
- The `zzz` and `ponder` passive FX are expected to come from clip-mark
  `spawns` presets ((2532)).
- Verification:
  - a node test: under `update` with a declared expression, host posture
    changes never alter blink or head cues
  - a Chromium test: eyes, blink and the `zzz` spawn follow the script's
    sleep state
  - Studio parity stays green

### Phase 4: Retire legacy co-lead choreography and `S.dozing`

Depends on Phases 1–3 and on the (2725) outcome.

- Under (2725)=a: run the built-in default conductor for legacy, fallback
  and base-omitting packs. Then delete:
  - the activity weights and `classifyActivity` behavior paths
  - phone modes, browse, and the gesture/snapshot phone choreography
  - the knock-recoil and merong breakouts and idle roam
  - the forced override beats that only the legacy path reaches
  - the 45 s doze timer, `S.dozing`, `beats.doze`, `phoneWake`'s doze
    refresh, and the co-lead stage readers that remain
- Keep the laptop-swap path and the actuator module.
- Under (2725)=b: move the same code into one lazily loaded legacy module,
  and delete only the v3-path gates.
- Shrink `dashboard-companion-stage.js` and `dashboard-companion-vrm.js`
  well under the size guard.
- Update `ai-docs/manuals/companion-pet-rigging.md`:
  - Declarative conductor: Omitted fields per (2725)
  - Runtime Playback: procedural layers are now actuators only
- Add the release-compatibility row 41 amendment with the tier (2725)
  fixes.
- Verification:
  - Chromium tests for each pack contract (v3 with base, v3 base-omitting,
    legacy `onEvent` / `tick`, `{ fallback: true }`)
  - `npm --prefix agents-plugin-tool/frontend run verify`
  - the targeted `go test ./internal/wsdashboard -run "TestCompanion"`
    browser tests on w5090 per the remote-build note
  - `git diff --check` clean
