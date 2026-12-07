---
title: "컴패니언 캐릭터 스테이트 머신 단일 권위 복구 및 전환·블렌딩 결함 수정"
related:
  261206-feat-companion-animgraph-montage-declarative-mixer: "source of (2535), Omitted fields, Remaining host reactions and the co-lead Constraints this ticket refines"
  261206-feat-companion-body-asset-director-and-pop-command: "directed clip becomes the base over the script base ((2587), (2594)); H-3 keeps the script base when a directed beat has no clip"
  261201-research-companion-sandbox-state-machine-and-optimize-skill: "sandbox state-machine research; this ticket fixes the shipped default pack and host seams it studies"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 0ee6122a7cd79443
sage-review-completeness-reviewed: 0ee6122a7cd79443
completed: 2026-12-07
---

# Companion state machine: restore single authority and fix transition and blending defects

## Background

The shipped default pack (`assets/companion/default-pack/state-machine.js`)
exports `update(dtMs, events, ctx)`, so the host runs it as the declarative
conductor decided in (2535): while a script exports `update`, the host applies
no out-of-band behavior override. An audit on 2026-12-07 found eight defects
where the host still overrides the script, the script contradicts itself, or
a transition drops or pops the pose. The owner chose one ticket for all eight
((2711)=a).

Paths below are relative to `agents-plugin-tool/internal/wsdashboard/assets/`
unless they start with `agents-plugin-tool/`. Coordinates are evidence at
`1d48476e0`; find edit targets by the named function.

- **C-1 Brain phase has two writers.** The Go route always carries `phase`
  in the brain-state payload (`agents-plugin-tool/internal/wsdashboard/companion_brain_route.go:223-238`)
  and emits a `brain_phase` record when normalized activity changes, including
  count or reply-ID changes (`agents-plugin-tool/internal/wsdashboard/companion_brain_route.go#L260-L295`). The
  reflex forwards the payload to `commitBrainState`, which fires `brain:phase`
  only on change (`dashboard-companion-state-machine.js:140-160`), and for the
  release kinds also calls `reportSignal("brain:state", ...)` under `update`
  (`dashboard-companion-reflex.js:230-282`, the extra call at `:269-274`). The
  default pack handles both: `brain:phase` (`state-machine.js:869-875`) and
  `brain:state` mapped `work_start → working`, `subagent →
  waiting_subagent`, else `idle` (`:876-882`), each through
  `handleBrainPhase`. Consequences:
  - A `subagent` event while the Brain is still working rewrites
    `brainPhase` to `waiting_subagent` and queues `phone_putdown`. The next
    batch's `ctx.brain` resync (`:962-968`) sees `working` again and queues
    `phone_hold`, so the phone flickers.
  - A `work_start` arriving in the same batch as the `brain:phase` edge
    runs `handleBrainPhase` twice. The first call sets `holdingPhone = true`
    (`:303`), so the second skips `phone_hold` (`:300-302`). The accepted
    candidate (the later one on a priority tie, `consider` uses `>=` at
    `:850-855`) goes straight to the browse/typing loop with no pickup.
- **C-2 Co-lead choreography runs under `update`.** `S.coLead.step` runs
  every frame (`dashboard-companion-vrm-avatar.js:586-596`), and `step` does
  not know whether the script owns the base. Its behavior weights
  (`dashboard-companion-vrm-colead.js:259-277`, from `classifyActivity` in
  `dashboard-companion-vrm-pose.js:202-232`) still apply. So do:
  - the idle browse phone mode (`vrm-colead.js:125-141`)
  - snapshot phone modes through `setPhoneState`, whose phone-active branch
    picks up the phone (`:614-635`, pickup at `:626-627`) and starts the
    merong lean breakout (`:632`)
  - `triggerGesture` (`:571-590`)
  - the knock-recoil breakout from `triggerKnock` (`:534-561`, `:547`)
  - idle roam (`dashboard-companion-vrm-colead-frame.js:285-287`)
  - the ghost-phone sync, which runs whenever the clip does not own the
    phone (`dashboard-companion-vrm.js:329-334` →
    `vrm-colead.js:61-64`)

  Only the co-lead *sentinel clip* yields to a script base
  (`vrm-avatar.js:597`). The same switch already exists for the laptop-swap
  path: `S.updatePathActive` (`vrm-colead.js:147-174`, setter `:374-377`,
  driven from `dashboard-companion-state-machine.js:747`).
- **C-3 Doze timer and passive expression/fx desync.** Under `update` the
  stage still runs the 45 s doze timer (`dashboard-companion-stage.js:739`)
  and picks the passive beat from it or the posture (`:740`). The passive
  `doze` beat is `{perched, idle_doze, cursor, fx zzz}`; `replying`, `tool`
  and `permission` use expression `focused`, and `error` uses `cry`
  (`dashboard-companion-scenarios.js:13-26`). `composeBeat` overrides the
  passive expression only when the script sets one
  (`dashboard-companion-state-machine.js:194-208`). The default pack never
  emits `expression` (`buildMixerState`, `state-machine.js:728-781`).
  Consequences:
  - The character closes its eyes (`idle_doze` holds blink at 1.0,
    `dashboard-companion-vrm-expr.js:419-422`) and shows the `zzz` badge
    (`dashboard-companion-stage-signals.js:704-732`) while the script's body
    is awake.
  - While the script's body sleeps, the expression shows awake.
  - `idle_doze` also feeds co-lead `sleepy` through `classifyActivity`.
- **H-1 State changes before acceptance.** These functions change body state
  while they build a candidate, before `enqueueCandidate` (`:241-269`)
  decides whether to accept it:
  - `prependRecovery` (`:210-237`): `slackingOnPhone`, `holdingPhone`,
    `asleep`, `deepAsleep`
  - `handleBrainPhase` (`:286-326`): `holdingPhone`, `slackingOnPhone`,
    `asleep`
  - `advanceIdleRoutine` (`:639-722`): `idleStage`, `asleep`,
    `holdingPhone`, `idleBreakFlip`

  A candidate that loses in `consider` or is refused by `enqueueCandidate`
  (cooldown, lower priority than a playing one-shot) still leaves those
  changes behind. The body state then disagrees with the clip on screen, and
  an idle stage is skipped for good.
- **H-2 Hover and scroll wake the companion.** Live signals emit
  `ui:pointer` `{action: "hover"}` on every hover change
  (`agents-plugin-tool/frontend/src/lib/companion-state-machine/live-signals.ts:163`).
  `handlePointer` resets idle for every pointer event and wakes a sleeping or
  slacking companion (`state-machine.js:602-621`). `ui:scroll` does the same
  through `handleUserPresence` (`:623-633`, case at `:950-954`).
- **H-3 A directed beat without a clip drops the script base.** Under
  `update`, `sync` sends every directed beat (priority 62) to
  `applyLegacyBase` (`dashboard-companion-clip-v2.js:296-305`). A
  quip/expression/fx/gaze-only beat (`directedCommand`,
  `dashboard-companion-scenarios.js:288-322`) has no action key, so the entry
  is `null` and the mixer gets `base: null` (`clip-v2.js:239-241`): the body
  drops to the procedural neutral pose for the beat. `vrm-avatar.js:580-581`
  also treats any directed beat as base-owning, so the co-lead sentinel
  returns during that beat.
- **M-1 Redundant state pushes and an uncached-clip pop.**
  - `clipRt.sync` runs every frame (`vrm-avatar.js:602-603`). On the
    script-owned path it re-normalizes the layers and calls
    `mixer.setState` each time (`applyScriptOwnedState`,
    `clip-v2.js:171-183`).
  - On a base identity change, `reconcileLane` releases the active slot
    into the outgoing slot before it resolves the new program
    (`agents-plugin-tool/frontend/src/lib/companion-clip-v2/layered-mixer.ts:503-525`).
    `tryActivateLane` returns early when the program is not cached yet
    (`:382-386`). So while an uncached clip loads, the base fades toward
    neutral and then the new clip fades in: a visible pop.
  - On the legacy-adapter path, an uncached entry calls `mixer.stop(true)`
    or an immediate `base: null` (`clip-v2.js:266-270`).
- **M-2 Durations and dead or missing event cases.**
  - `DUR` (`state-machine.js:37-55`, which claims it matches
    `clips-v2/*.clip2.json`) has `phone_hold: 1720`. The pack clip and
    catalog say `dur 1.64` (`default-pack/clips-v2/phone_hold.clip2.json`,
    `catalog.json` `duration_s 1.64`).
  - `dizzy_hold: 2600` holds the looping `dizzy` clip (`dur 3.2`,
    `loop: true`) for 81% of a cycle (`:413-424`) before `dizzy_shake`.
  - Every other `DUR` entry matches its pack clip.
  - `user:message_send` is in the event union (`types.ts:218`) and the live
    producers (`live-signals.ts:204`), but the default pack has no case for
    it.
  - `case "ui:hover"` (`:950`) is dead: no event kind `ui:hover` exists in
    the union (`types.ts:195-222`) or in any producer.

## Decisions

- **(2711) One ticket for all eight defects (owner, 2026-12-07, `a`).**
  Rejected: (2711)=b, a split per defect class.
- **(2712) Hover and scroll policy (owner, 2026-12-07, `b`).**
  - A `ui:pointer` with `action: "hover"` is ignored entirely: no idle
    reset, no wake.
  - `ui:scroll` resets idle only while `!state.asleep &&
    !state.slackingOnPhone`, and never wakes.
  - Explicit interactions reset idle and wake as before: click/poke,
    typing, `user:message_send`, and lead activity.
  - Rejected: (2712)=a and (2712)=c.
- **(2714) Co-lead choreography and every breakout stop while the script
  owns the base (owner, 2026-12-07, `b`; C-2).**
  - "Script owns the base" means all three hold: `update` is active, the
    `MixerState` `base` is not omitted, and no directed beat with a
    resolvable clip (2719) is playing.
  - While it holds, the host stops all legacy `S.coLead` behavior
    choreography:
    - activity-driven weights (knock jolt, annoyed, sleepy, working)
    - phone modes from snapshots, idle browse, and `triggerGesture`
    - idle roam
    - the ghost-phone sync
    - every breakout: knock-recoil, the merong lean, and the `bleed`
      breakout on `ask.open` / `session.error`
  - Kept: only the pure procedural physical layers, which are desk keyboard
    reach, the rail-alert desk lock, and phone-arm IK. Also kept: the knock
    FX ring, label, and `POST /api/companion/knock`, because `triggerKnock`
    still classifies the knock.
  - A pack that omits `base` keeps today's full co-lead behavior, breakouts
    included (Omitted fields).
  - Consequence (fact, no new choice): the rail-alert desk lock is keyed
    to the rail-alert bleed breakout. `fire` starts that bleed with
    `reason: "rail-alert"` on `ask.open` / `session.error`
    (`dashboard-companion-stage-signals.js:529-532`), and the lock weight
    is non-zero only while `breakout.reason === "rail-alert"`
    (`dashboard-companion-vrm-avatar.js:654-656`). Under a script-owned
    base the lock stays wired but has nothing to fire on. It still applies
    whenever the bleed runs, which happens when the base is omitted or a
    directed beat with a clip plays.
  - Directed (Puppeteer) breakouts follow the same predicate. A directed
    beat with a resolvable clip ends script ownership, so its `breakout`
    (`dashboard-companion-scenarios.js:308`) runs and co-lead behavior
    resumes while that beat plays. A clip-less directed beat leaves the
    script owning the base (2719), so its breakout is suppressed.
  - Consequence (fact, no new choice): phone-arm IK is driven only by
    `S.phoneTypingWeight` (`dashboard-companion-vrm-colead.js:66-69`). That
    weight is non-zero only in the co-lead `typing` phone mode, whose
    production sources (snapshot phone modes, idle browse,
    `triggerGesture`) are all suppressed above. Under a script-owned base
    the IK stays wired but has no driver, as with the rail-alert desk
    lock. Desk keyboard reach likewise applies only when no clip owns the
    arms (`deskAvailable` needs `!steppedClip`,
    `dashboard-companion-vrm-avatar.js:648`).
  - This explicitly reverses the montage ticket's "Remaining host reactions
    under `update`", which kept the `bleed` breakout
    (`.done/261206-feat-companion-animgraph-montage-declarative-mixer.md:251-252`).
    It also narrows that ticket's Constraints, which kept "breakout" among
    the co-lead procedural layers (`:514-524`). Reason: (2535) gives a
    script that owns its base sole behavior authority, and the bleed lean
    moves the body out from under that base.
  - Per (2723)=a, the long-term declarative bleed/posture API (v3) and the
    deletion of the legacy `S.coLead` choreography code go to the separate
    follow-up `261207-refactor-companion-v3-full-authority-and-colead-retirement`
    (roadmap, `todo/`). This ticket only gates the code; it deletes none.
  - Rejected:
    - a: keep the bleed breakout, which keeps a host behavior override
      under a script base.
    - c: gate only the activity weights, which leaves the phone flicker
      and the breakouts over a script base.
- **(2715) While the script owns the base, the host doze timer is off and
  the passive `doze` beat is never selected (announced, confirmed
  2026-12-07; C-3).**
  - Citation: (2535). The 45 s timer (`dashboard-companion-stage.js:739`)
    is host-timed idle behavior. The `doze` beat's `perched` pose
    contradicts a script base, and such a script runs its own idle routine
    (`advanceIdleRoutine`).
  - A pack that omits `base` hands the base to the host passive, doze
    included (Omitted fields), so it keeps the timer.
  - Omitted fields
    (`.done/261206-feat-companion-animgraph-montage-declarative-mixer.md:310-315`)
    also keep the posture-derived passive expression and fx for the other
    activities (`focused`, `cry`, `ponder`). They report agent state, not
    host-timed behavior.
  - The `zzz` badge becomes reachable as a script `spawns` preset under
    `261206-feat-companion-clip-mark-animnotify-spawn` (2532), which is
    still in `ready/`. That ticket ships the preset and channel but does
    not make the default pack emit it. Having the default pack's sleep
    emit a `zzz` spawn belongs to the follow-up
    `261207-refactor-companion-v3-full-authority-and-colead-retirement`.
    Until then a script-owned sleep shows no `zzz` badge: a known, accepted
    visual gap of this ticket.
- **(2716) The default pack declares `expression: "idle_doze"` while asleep
  and otherwise omits `expression` (technical, confirmed 2026-12-07;
  C-3).**
  - Omitting it keeps the posture-derived `focused` / `cry`, which match
    the agent state the pack's phone choreography already follows.
    Declaring only where the pack's body state diverges is the minimum
    ownership that closes the desync.
  - Rejected: always declaring (`idle` while awake), which would hide
    agent-state expressions for no gain.
- **(2717) `brain:phase` plus the `ctx.brain` resync are the default pack's
  only Brain-phase authority, and the host keeps emitting `brain:state`
  (announced, confirmed 2026-12-07; C-1).**
  - Citation: the manual defines `brain:phase` as the phase edge and leaves
    it to the pack (`ai-docs/manuals/companion-pet-rigging.md:278-285`).
  - `brain:state` is in the event union (`types.ts:195-222`) that
    third-party `update` packs may consume.
  - The default pack's `brain:state` case stops calling `handleBrainPhase`
    and stops setting `sawBrainEvent`.
  - Rejected: removing the host `brain:state` emission, which would change
    an event surface shipped packs see (`ai-docs/manuals/release-compatibility.md`).
- **(2718) Handlers build pure candidates; body-state changes commit only on
  acceptance; world facts apply at once (technical, confirmed 2026-12-07;
  H-1).**
  - Body state: `holdingPhone`, `slackingOnPhone`, `asleep`, `deepAsleep`,
    `idleStage`, `idleBreakFlip`. Each candidate carries these as a delta
    that `enqueueCandidate` applies only when it accepts the candidate.
  - World facts apply when the event is read: `brainPhase`,
    `brainReplying`, `leadPhase`, voice/typing activity, and idle resets.
  - A Brain-phase candidate that `enqueueCandidate` refuses sets a
    `pendingBrainPhase` flag. The flag clears when that transition, or any
    later accepted candidate that settles the phone for the current
    `brainPhase`, is accepted. While the flag is set, the next tick
    rebuilds the candidate through `handleBrainPhase`'s own entry
    conditions (`state-machine.js:291`, `:314`).
  - The retry is not keyed on a generic "holding phone vs. phase" test.
    That test would misread the companion-messenger typing hold
    (`state-machine.js:578-591`) as a disagreement and queue
    `phone_putdown` every tick.
  - The same delta rule covers `handleTypingActivity`, which also changes
    `asleep` / `holdingPhone` before acceptance.
  - `consider` keeps latest-wins on a tie (`>=`), consistent with
    `enqueueCandidate` admitting equal priority.
  - Rejected: snapshot-and-restore of the state object around each handler.
    It has to know every field and breaks silently when a field is added.
- **(2719) A directed beat without a resolvable clip keeps the script's base
  and overlays (technical, confirmed 2026-12-07; H-3).**
  - Resolvable: `liveBeatActionKey` yields a key, and the key maps to an
    entry (a `std:` key, or a non-null `selection(...)` result). A beat
    with no key, or with a key the pack cannot resolve, keeps the script
    base.
  - The beat still contributes its expression, gaze, quip, and fx through
    `composeBeat`.
  - The manual's "Directed Puppeteer beats replace the base"
    (`companion-pet-rigging.md:312-313`) and the montage ticket's
    Constraint "While a directed beat plays it is shown through the
    adapter as the base layer over the script's base"
    (`.done/261206-feat-companion-animgraph-montage-declarative-mixer.md:518-520`)
    both narrow to beats that carry a resolvable clip. This matches the body-asset-director ticket's rule that a
    directed clip becomes the base ((2587), (2594)).
  - Rejected: every priority-62 beat owning the base, which drops the body
    to neutral for a beat with no motion.
- **(2720) The clip runtime pushes state only on change, and the mixer keeps
  the current base until an uncached target resolves (technical, confirmed
  2026-12-07; M-1).**
  - `applyScriptOwnedState` is dirty-flagged. The flag is set by
    `setMixerState`, `warm`, a directed-beat start or end, and every call
    that clears the mixer: `stop()` (`clip-v2.js:332`, reached from the
    `renderClip` error path at `dashboard-companion-vrm.js:359-362`), the
    legacy VRMA branch (`clip-v2.js:243-246`), and `suspend(false)`.
    Without these, an unchanged script state (the default pack returns
    `null` for unchanged state, `state-machine.js:762-764`) would leave the
    base at neutral after a stop. Reason:
    `ai-docs/manuals/performance.md` asks for no redundant per-frame
    allocation on interactive paths.
  - Base lane: on a base identity change whose program does not resolve
    yet, the current active slot keeps playing. Its release waits until
    `tryActivateLane` succeeds, and then the two crossfade.
  - The legacy adapter's uncached branch likewise keeps the current mixer
    state while the asset loads.
  - Rejected:
    - relying on `reconcileLane`'s same-identity path every frame
    - releasing the base at once
    - `mixer.stop(true)`

    Each of these shows a fade to neutral and back.
- **(2721) `DUR.dizzy_hold` becomes 3200, one full `dizzy` cycle (technical,
  confirmed 2026-12-07; M-2).**
  - The hold then ends at the loop seam, which is the authored cycle
    boundary. Today it cuts 81% into the cycle under an 80 ms crossfade
    into `dizzy_shake`.
  - Not verified: whether the seam pose is closer to `dizzy_shake`'s first
    frame than the 2,600 ms pose. The Phase 1 browser check compares both
    and records the result.
  - `phone_hold` becomes 1640 as a fact correction, matching the clip
    `dur`.
  - Rejected: keeping 2600.

## Constraints

- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
  The TypeScript under
  `agents-plugin-tool/frontend/src/lib/` builds through the frontend
  pipeline. Never hand-edit `assets/generated/`.
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
  Tests are event-driven, with
  bounded waits and no added raw Go timers.
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
  No per-frame allocation or
  redundant `setState` added on the render path. No file operation is
  added.
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
  See Compatibility
  below.
- Convention: ai-docs/manuals/companion-pet-rigging.md. Update its
  declarative-conductor section for the new host rules (Phase 2).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
  The default pack
  and the rigging manual's reference text ship downstream. Neither gets
  ticket stems, decision IDs, or internal codenames in comments or prose.
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Compatibility: T0.**
  - No MCP tool, `/mcp` hello, shared store, tracker event type, or manifest
    field changes.
  - The `MixerState` fields and the update event union are unchanged
    (`types.ts:44-51`, `types.ts:195-251`). `expression` already exists in `MixerState`, and
    `brain:state` stays emitted (2717).
  - The default pack ships inside the binary with the host, so no skew
    between pack and host exists for it.
  - Third-party `update` packs keep their contract. The host changes are
    cosmetic rendering of the existing fields under
    `policy.cosmetic-avatar-max-t1` ((2518)): the doze timer off, the co-lead
    choreography gate, and directed beats without a clip.
  - Release-compatibility row 41 stays accurate. Phase 2 appends one
    sentence to it naming these host rules and their tests.
- **Source size and line endings.** Every hand-written source file stays
  strictly under 40,960 bytes and LF-only; never edit `.gitattributes`.
  Measured at `1d48476e0` (raw blob bytes, `git ls-files --eol` `i/lf`):

  | Edit target | Bytes | Headroom | Flag |
  |---|---:|---:|---|
  | `assets/dashboard-companion-stage.js` | 40,942 | 18 | net size ≤ 0; move the doze predicate out (Phase 1) |
  | `assets/dashboard-companion-vrm.js` | 40,997 | -37 | already over; do not edit. Gate the ghost-phone sync inside `vrm-colead.js` |
  | `assets/dashboard-companion-stage-signals.js` | 36,975 | 3,985 | doze predicate helper only |
  | `assets/dashboard-companion-state-machine.js` | 36,772 | 4,188 | `composeBeat` / doze gating |
  | `assets/dashboard-companion-vrm-avatar.js` | 37,408 | 3,552 | `scriptOwnsBase` into `coLead.step`, H-3 ownership |
  | `assets/dashboard-companion-vrm-colead.js` | 33,434 | 7,526 | C-2 gate |
  | `assets/companion/default-pack/state-machine.js` | 32,110 | 8,850 | C-1, C-3, H-1, H-2, M-2 |
  | `agents-plugin-tool/frontend/src/lib/companion-clip-v2/layered-mixer.ts` | 28,546 | 12,414 | M-1 deferred release |
  | `assets/dashboard-companion-vrm-colead-frame.js` | 21,018 | 19,942 | idle roam gate |
  | `assets/dashboard-companion-clip-v2.js` | 15,217 | 25,743 | H-3, M-1 |
  | `agents-plugin-tool/internal/wsdashboard/frontend-companion-brain-phase.test.js` | 39,454 | 1,506 | new cases go in a new test file |

  If the H-1 restructure pushes the default pack past its headroom, move
  pure helpers into a second pack module only if the pack loader supports
  it. Otherwise compact the script. Re-measure before commit.
- **Rig Studio parity.** The Studio simulator shares the layered mixer and
  runs the default pack (`frontend/src/lib/companion-rig-studio-author/sm-*.ts`).
  `sm-mixer-parity.test.ts` and `sm-playback.test.ts` must stay green, and
  live and Studio keep the same mixer semantics.
- **Untouched.**
  - Legacy `onEvent` / `tick` packs and the classic runner path.
  - Packs that omit `base`: they keep today's sentinel, co-lead choreography
    and doze passive.
  - The Puppeteer hold and `phone_putdown` in the reflex.
  - The Go brain route.
  - The knock FX ring, label and `POST /api/companion/knock`.

## Prior Decisions

- 261206-feat-companion-animgraph-montage-declarative-mixer (2026-12-06,
  Decisions): "(2535) Architecture" — the host applies no out-of-band
  behavior override while a script exports `update`. Bearing: constrains
  C-1, C-2, C-3.
- 261206-feat-companion-animgraph-montage-declarative-mixer (2026-12-06,
  Decisions): "Omitted fields" — an omitted base, gaze or expression falls
  to the host passive. Bearing: constrains (2715), (2716).
- 261206-feat-companion-animgraph-montage-declarative-mixer (2026-12-06,
  Decisions): "Remaining host reactions under `update`" — knock FX/label/POST
  and the bleed breakout stay. Bearing: contradiction, resolved by
  (2714)=b: under a script-owned base the bleed breakout is suppressed;
  the knock FX/label/POST stays.
- 261206-feat-companion-body-asset-director-and-pop-command (ready,
  (2587), (2594)): a directed clip becomes the base over the script base.
  Bearing: compatible with (2719); when it lands, the resolvable-clip
  predicate is the single place its directed `clip` extends.
- 261206-feat-companion-animgraph-montage-declarative-mixer (2026-12-06,
  Constraints): "While a directed beat plays it is shown through the
  adapter as the base layer over the script's base" (`:518-520`). Bearing:
  narrowed by (2719) to directed beats with a resolvable clip.
- ed6ee0122 (2026-12-07, commit): "Normalize stale phone_hold catalog duration from 1.72 to actual 1.64 seconds." — bearing: supports
- 261206-feat-companion-animgraph-montage-declarative-mixer (2026-12-06, commit): "Keep legacy runner arbitration and directed priority-62 commands while update scripts own declared layers, expression, and gaze; preserve procedural evaluator targets through pose ownership." — bearing: constrains
- 613e8e717 (2026-12-06, commit): "Keep active and retiring membership disjoint, recycle the oldest eligible retiring lane, preserve lanes reintroduced in the same desired state" — bearing: constrains
- 8c1ac5433 (2026-12-01, commit): "Reuse the avatar's native keyboard reach and desk lock for authored clips. The authored target gives the plane height for reach and world wrist position for lock." — bearing: constrains
- b225d6760 (2026-11-30, commit): "Browse is a phone mode rather than a stage beat: reusing the phone hold, putdown and swap parking gives every higher beat a clean exit for free." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | default pack; stage, stage-signals, state-machine, avatar, colead, colead-frame, clip-v2 assets; layered-mixer.ts; tests; two manuals |
| scope.surface | cross-module | Worker-side pack script, stage/clip runtime host, VRM co-lead, shared TS mixer |
| scope.new_public_symbol | no | `coLead.step` gains an input member; no exported API added |
| scope.new_type_contract | yes | Phase 1 adds scriptOwnsBase to coLead.step input; MixerState and event union remain unchanged (types.ts#L44-L51, types.ts#L195-L222) |
| scope.test_surface | new-files | new node test files beside the full `frontend-companion-brain-phase.test.js`; existing TS mixer and stage-update tests extended |
| complexity.reuse_points | confirmed | `S.updatePathActive` gate, `composeBeat`, `liveBeatActionKey`, `reconcileLane` / `tryActivateLane` |
| complexity.side_effect_risk | moderate | host gating changes rendering for every `update` pack; mixer change affects Studio parity |
| risk.correctness | high | candidate commit ordering, retry of refused phase transitions, ownership predicates across three files |
| risk.fit | moderate | stage.js has 18 bytes of headroom; vrm.js is already over the size limit |
| risk.test | high | needs unit, TS mixer, Studio parity and Chromium browser coverage |
| risk.security_or_contract | moderate | Host ownership and omitted-field behavior change for third-party update packs; event union and sandbox stay unchanged |

## Phases

### Phase 1: Default pack authority, host gates, and mixer transitions

Goal: with the default pack active, the character's body, expression and fx
follow the script alone. Transitions neither flicker, nor skip stages, nor
pop.

- Default pack (`assets/companion/default-pack/state-machine.js`):
  - C-1 per (2717): the `brain:state` case no longer drives phase.
  - H-1 per (2718): handlers return pure candidates with a body-state delta;
    `enqueueCandidate` applies the delta on acceptance; a refused
    Brain-phase transition is retried per the `pendingBrainPhase` rule in
    (2718). `prependRecovery`, `handleBrainPhase`,
    `advanceIdleRoutine`, the idle-stage counters, and the batch-final
    `laptopSteadyStep` rewrite all follow it.
  - H-2 per (2712): hover ignored; scroll resets idle only while awake and
    not slacking, and never wakes; `user:message_send` resets idle and wakes
    like typing; `case "ui:hover"` removed.
  - C-3 per (2716): `buildMixerState` emits `expression: "idle_doze"` while
    `state.asleep`, and the emitted-state key includes it.
  - M-2: `phone_hold` 1640; `dizzy_hold` per (2721).
- Host:
  - C-3 per (2715): while the script owns the base, the doze timer and the
    passive `doze` beat are off; a pack omitting `base` keeps them. Make
    room in `dashboard-companion-stage.js` (net size ≤ 0) by moving the doze predicate into a helper beside the knock
    classification in `dashboard-companion-stage-signals.js`, which already
    reads `S.dozing` (`:256`).
  - C-2 per (2714): `vrm-avatar.js` passes `scriptOwnsBase` into
    `coLead.step`; `vrm-colead.js` / `vrm-colead-frame.js` gate the
    suppressed behaviors on it, including the ghost-phone sync inside
    `syncPhoneToHand` (no edit to `vrm.js`) and every breakout start
    (`triggerKnock` recoil, the `triggerGesture` / `setPhoneState` merong
    lean, the `ask.open` / `session.error` rail-alert bleed in `fire`,
    `dashboard-companion-stage-signals.js:529-532`, and a clip-less
    directed beat's breakout); gate them at one co-lead entry
    (`triggerBreakout`) so every caller is covered. The gate evaluates
    ownership when called, not from the last frame's `step` input.
    `command()` starts a directed beat (`S.runner.direct`,
    `dashboard-companion-stage-signals.js:489-491`) and then its breakout
    (`:493-498`) in the same call, before the next `step`. The
    pending-breakout replay (`dashboard-companion-vrm.js:503-507`) is
    another caller. So ownership comes from the runner's current directed
    beat plus the clip runtime's resolvable-clip predicate (2719). A
    breakout already running when ownership begins eases out.
    The ghost-phone gate forces weight 0, so the phone returns to its desk
    rest (`dashboard-companion-vrm-props.js:348-370`); skipping the
    `syncPhoneToHand` call would leave the phone where a clip released it. No
    co-lead code is deleted (the follow-up
    `261207-refactor-companion-v3-full-authority-and-colead-retirement`
    owns retirement).
  - H-3 per (2719): `clip-v2.js` `sync` falls through to the script-owned
    state when the directed beat has no resolvable clip (no action key, or
    a key with no entry), and `vrm-avatar.js` treats only a directed beat
    with a resolvable clip as base-owning (the same predicate, exposed by
    the clip runtime so both files agree).
  - M-1 per (2720): dirty-flagged `applyScriptOwnedState`, deferred base
    release in `layered-mixer.ts`, and the legacy adapter's uncached branch
    keeping the current state.

Verification:
- Node unit tests in a new `frontend-companion-default-pack-authority.test.js`
  (or similarly named new file), driving the default pack's `update`
  directly:
  - one `brain:state` `subagent` while `ctx.brain.phase` is `working`
    produces no `phone_putdown` and no flicker over three batches
  - `work_start` plus the `brain:phase` edge in one batch yields
    `phone_hold` then the loop
  - a candidate refused by cooldown or priority leaves the body state
    unchanged, and the idle stage it carried fires on a later tick
  - hover never resets idle; scroll resets only while awake and does not
    wake from sleep or slack; poke, typing and `user:message_send` wake
  - `expression: "idle_doze"` appears exactly while asleep
  - a parity test reads every `default-pack/clips-v2/*.clip2.json` `dur`
    and asserts each one-shot `DUR` entry equals it. `dizzy_hold` has no
    clip file; the test maps it explicitly to one cycle of the looping
    `dizzy` clip (2721)
  - a refused Brain-phase candidate is retried until accepted, and a
    messenger typing hold while the Brain is idle never queues
    `phone_putdown` repeatedly
- TS tests:
  - `layered-mixer.test.ts`: a base identity change to an unresolved
    program keeps the old slot at full weight until the resolver returns
    it, then crossfades; same-identity `setState` calls do not allocate new
    slots
  - `stage-update-integration.test.ts`: a directed quip-only beat leaves the
    script base active
  - the Studio `sm-mixer-parity` and `sm-playback` tests stay green
- Host node tests (new file):
  - under `update` with a script base, co-lead weights, phone modes,
    knock-recoil and merong breakouts, idle roam and the ghost-phone sync
    stay idle, and the `ask.open` / `session.error` bleed breakout does not
    start (so the rail-alert desk lock does not engage), while desk reach
    and the knock FX/label/POST still fire; phone-arm IK stays wired
    (checked with a forced `phoneTypingWeight`) but has no production
    driver
  - a directed beat with a resolvable clip and `breakout: "bleed"` started
    through `command()` starts the bleed in the same call, and co-lead
    behaviors resume while it plays; a clip-less directed beat with a
    breakout does not start it
  - after `clipRt.stop(true)` with an unchanged script state, the next
    frame restores the script base
  - the ghost-phone gate returns the phone to its desk rest
  - with base omitted, today's behavior is unchanged, the rail-alert bleed
    and its desk lock included
  - the doze timer never sets the `doze` passive under `update` with a
    script base, and still does with base omitted
- Chromium browser test (extend
  `agents-plugin-tool/internal/wsdashboard/companion_state_machine_stage_browser_test.go`):
  - with the default pack, a Brain `subagent` event during work shows no
    phone putdown
  - 60 s of simulated idle with hover moves keeps the doze passive off and
    the eyes open
  - a quip-only directed beat keeps the base clip, sampled from the mixer
  - a first use of an uncached clip shows no frame at neutral weight
  - `dizzy_hold` at 2600 vs 3200, compared side by side to settle (2721)
- Gates:
  - `npm --prefix agents-plugin-tool/frontend run verify`
  - the targeted `go test ./internal/wsdashboard -run "TestCompanionStateMachine"`
    browser tests on w5090 per the remote-build note
  - every touched file strictly under 40,960 bytes and LF-only
  - `git diff --check` clean

### Result (677cf08ec) - 2026-12-07

Landed Phase 1 across commits `be9da671d`, `38f22892c`, `41715b790`, `cd5c9cf6d`, `98bd9c03f`, `51e71bb0a`, `7a345cb88`, and `677cf08ec`:

- **Default pack (`assets/companion/default-pack/state-machine.js`, 33,998 B):**
  - C-1 `(2717)`: `brain:state` no longer drives `handleBrainPhase` or sets `sawBrainEvent`; `brain:phase` and `ctx.brain` are the sole Brain-phase authority.
  - H-1 `(2718)`: candidate builders (`prependRecovery`, `handleBrainPhase`, `advanceIdleRoutine`, `handleTypingActivity`, batch-final `laptopSteadyStep`) emit pure body-state deltas applied only on `enqueueCandidate` acceptance, with `pendingBrainPhase` retry on refused Brain-phase transitions.
  - H-2 `(2712)`: `ui:pointer` hover ignored; `ui:scroll` resets idle only while awake and not slacking; `user:message_send` resets idle and wakes like typing; dead `ui:hover` case removed.
  - C-3 `(2716)`: `buildMixerState` emits `expression: "idle_doze"` strictly while `state.asleep` and includes it in the emitted-state key.
  - M-2 `(2721)`: `DUR.phone_hold = 1640`, `DUR.dizzy_hold = 3200`.
- **Host authority gates (`dashboard-companion-{clip-v2,scenarios,state-machine,stage-signals,stage,vrm-avatar,vrm-motion,vrm-colead-state,vrm-colead,vrm-colead-frame}.js`; `dashboard-companion-stage.js` reduced 149 B to 40,793 B; `dashboard-companion-vrm.js` untouched):**
  - C-3 `(2715)`: `signals.computeDozing` disables the 45 s doze timer and passive `doze` beat while `C.stateMachine.scriptOwnsBase` holds; omitting `base` preserves them.
  - C-2 `(2714)`: `vrm-avatar.js` forwards `scriptOwnsBase` to `coLead.step`; `vrm-colead.js`, `vrm-colead-frame.js`, and `vrm-motion.js` suppress co-lead activity weights, snapshot/browse/gesture phone modes, idle roam, ghost-phone sync (forcing weight 0 to desk rest), and all breakouts at live `triggerBreakout` (easing out any active breakout via `easeOut()`), while retaining desk keyboard reach, wired rail-alert desk lock, wired phone-arm IK, and knock classification/FX/POST.
  - H-3 `(2719)`: shared `C.clipV2.resolveDirectedClip` / `hasDirectedClip` keeps the script's base and overlays active on clip-less directed beats while still applying expression, gaze, quip, and fx.
  - M-1 `(2720)`: dirty-flagged `applyScriptOwnedState` (re-dirtied on `setMixerState`, `warm`, directed start/end, `stop`, legacy VRMA, and `true -> false` `suspend`), and uncached legacy adapter path retaining active mixer state.
- **Shared layered mixer (`layered-mixer.ts` 30,581 B, `player-slot.ts` 6,821 B):**
  - M-1 `(2720)`: deferred base release in `reconcileLane` / `tryActivateLane` until the replacement resolves and fits within `MAX_EXPANDED_INSTANCES`, preserving active fade params and revert-to-active without reallocation.
  - Independent `code-review-lite` (`0ba2f241-01-findings.md`, 1 Important finding) identified that a finishing one-shot base could clear `lane.active` and emit neutral frames while its replacement remained unresolved; fixed in `677cf08ec` via `stepSlot(..., holdWhilePending)` and `releaseLaneActive(..., reanchorFade)` plus strengthened tests in `layered-mixer.test.ts`.
- **`dizzy_hold` 2600 vs 3200 comparison settling `(2721)`:**
  - Measured in Chromium (`TestCompanionStateMachineDefaultPackAuthorityBrowser`, 5 ms step, 80 ms crossfade into `dizzy_shake`, 132 pre-IK bone channels + three-column live VRM/IK captures at 0 ms / 40 ms / 80 ms): `2600 ms` yielded `rmsDeltaDeg = 0.4152°`, `maxAbsDeltaDeg = 3.7958°`, `maxFrameVelocityDegPerSec = 1141.70°/s`; `3200 ms` yielded `rmsDeltaDeg = 0.3885°` (-6.4%), `maxAbsDeltaDeg = 3.0764°` (-19.0%), `maxFrameVelocityDegPerSec = 1141.70°/s`. Side-by-side visual inspection of the live VRM seam sheets confirmed `3200 ms` produces visibly smaller head tilt and arm realignment into `dizzy_shake`, settling `DUR.dizzy_hold = 3200`.
- **Verification (final post-review-fix commit `677cf08ec` on `w5090`):**
  - `node agents-plugin-tool/frontend/build.mjs --install`: PASS (37 bundles, 237 ms).
  - `npm --prefix agents-plugin-tool/frontend run verify`: PASS (`tsc` production + test, 2,387 / 2,387 tests pass, 0 fail, 0 skip; includes `layered-mixer.test.ts`, `stage-update-integration.test.ts`, `sm-mixer-parity.test.ts`, `sm-playback.test.ts`).
  - `go test -v ./internal/wsdashboard -run "TestCompanionStateMachineStageBrowser|TestCompanionStateMachineDefaultPackAuthorityBrowser|TestFrontendCompanionAuthorityContracts|TestFrontendCompanionFrameCostContracts"`: PASS (package 36.148 s; StageBrowser 23.32 s, DefaultPackAuthorityBrowser 11.68 s across all 5 scenarios with 0 neutral frames on cold-load capture, AuthorityContracts 27 Node cases 0.70 s, FrameCostContracts 11 cases 0.31 s).
  - `go test ./internal/wsdashboard -run TestTestwaitRatchet`: PASS (1.160 s).
  - Every touched hand-written source file is strictly `< 40,960` B and `i/lf w/lf`; `dashboard-companion-vrm.js` and `assets/generated/` untouched; `git diff --check` clean.
- **Decisions / Observations:**
  - `TestCompanionStateMachineDefaultPackAuthorityBrowser` normalizes inherited background replying fixture sessions (`livesession`/`boardsession`) so `S.posture.activity` reaches `idle` cleanly during the 60 s doze-timer scenario.
  - Pre-existing unrelated baseline findings observed on `w5090` (untouched, outside scope): `TestCompanionStateMachineStudioBrowser` (`companion-state-machine-studio.browser.cjs:136`) expects `dataset.stateMachine === undefined` on a script-less VRM1 pack that now inherits the embedded default pack, and `companion-stage-window-pending.test.ts:86` flakes during the `:59.xxx` wall-clock second.

#### Edition (15691328c) - 2026-12-07

Addressed lead `code-review-lite` finding (`f7c14d47-01-findings.md`, `dashboard-companion-clip-v2.js:294`):

- Updated `applyLegacyBase` and `resolveProgram` in `dashboard-companion-clip-v2.js` (18,113 B) to push the unresolved legacy/directed replacement once to `mixer.setState(desired, pendingOpts)` (keeping overlay updates forwarded and synchronously filling v1 `loop`/`holdLast` inside `resolveProgram` before activation) so `baseLane.pending` stays `true` and `stepSlot(..., holdWhilePending)` preserves finishing one-shots past their duration and exit fade with zero neutral frames and zero per-frame `setState` spam.
- Extended `frontend-companion-host-authority.test.js` (20,972 B) to assert nonempty/nonzero source and state weights across 0.5 s of blocked download frames (past `dur: 0.2` and `fade: [0, 0.1]`) for looping legacy, one-shot legacy, and one-shot script bases under an uncached directed clip, followed by replacement activation; refreshed `ai-docs/manuals/release-compatibility.md` row 41 `clip-v2.js` line citations.
- Re-verified on `w5090`: `node agents-plugin-tool/frontend/build.mjs --install` PASS (37 bundles, 240 ms); `npm --prefix agents-plugin-tool/frontend run verify` PASS (`tsc` production + test, 2,387/2,387 pass, 0 fail, 0 skip); `go test -v ./internal/wsdashboard -run "TestCompanionStateMachineStageBrowser|TestCompanionStateMachineDefaultPackAuthorityBrowser|TestFrontendCompanionAuthorityContracts|TestFrontendCompanionFrameCostContracts"` PASS (45.017 s: StageBrowser 31.16 s, DefaultPackAuthorityBrowser 12.68 s, FrameCostContracts 0.25 s, AuthorityContracts 0.81 s); `go test -v ./internal/wstestutil -run "^TestTestwaitRatchet$"` PASS (1.53 s, 1.561 s pkg); `GOOS=windows go vet ./internal/wsdashboard/...` PASS (exit 0).

### Phase 2: Documentation and compatibility row

Depends on Phase 1's landed behavior.

- `ai-docs/manuals/companion-pet-rigging.md`, declarative-conductor
  section:
  - a script `base` suppresses host co-lead choreography, keeping the kept
    set of (2714): desk reach, the rail-alert desk lock, phone-arm IK and
    the knock feedback; every breakout, the `bleed` lean included, stops
  - the host doze timer is off under `update` (2715)
  - only directed beats with a clip replace the base (2719)
  - `brain:phase` is the phase authority and `brain:state` stays
    informational (2717)
  - follow the shipped-surface rules
- `ai-docs/manuals/release-compatibility.md`: append to row 41 the T0
  statement for these host rules with their source and test citations.

Verification: the manual text matches the landed code paths;
`git diff --check` is clean; no ticket stem or decision ID appears in
shipped prose.

### Result (864509945) - 2026-12-07

Landed Phase 2 across commits `d99b51087` and `864509945`:

- Updated `ai-docs/manuals/companion-pet-rigging.md` (`## Brain activity in state machines` and `## Declarative conductor and shared layered mixer`) to document script-owned `base` authority, suppression of host co-lead choreography and all breakouts with the kept pure procedural layers and knock feedback, suppression of the host 45 s doze timer and passive `doze` beat (and omitted `base`/`expression` inheritance), resolvable-clip directed beat precedence, deferred base release on uncached clips, and `brain:phase` vs informational `brain:state`.
- Appended to `ai-docs/manuals/release-compatibility.md` row 41 the T0 compatibility statement for these host authority and transition rules under the unchanged `MixerState` and event union (`policy.cosmetic-avatar-max-t1`), citing verified Phase 1 source coordinates (including `player-slot.ts:90-136` and updated `layered-mixer.ts` lines after `677cf08ec`) and the landed unit, TS, host, and Chromium browser tests.
- Verification: `git diff --check` clean; both manuals `i/lf w/lf`; shipped-surface grep (`26[0-9]{4}-|\(27[0-9]{2}\)|\(25[0-9]{2}\)|agents-plugin-|ai-docs/`) on `companion-pet-rigging.md` and `default-pack/state-machine.js` returned 0 matches; every cited file:line coordinate verified against worktree HEAD.
