---
title: "컴패니언 퍼페티어 옵트인 UI 직관화 및 룰 기반 부분 오버라이드·입 전용 대사 채널 분리"
parent: 261122-epic-werkschaft-lead-companion
related:
  261130-feat-ws-companion-three-tier-activation: 3-tier activation (off | messenger | avatar) and avatar-only Puppeteer gating
  261128-feat-ws-companion-puppeteer-and-full-lead-messenger: 3-tier Brain/Puppeteer/Reflex baseline and companion-command contract
  261129-research-companion-puppeteer-control-sheet: future Puppeteer Control Sheet & 2-axis FSM rework layered cleanly on avatar tier
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: ee23a51a7c939f8b
sage-review-completeness-reviewed: ee23a51a7c939f8b
completed: 2026-11-30
---

# Companion Puppeteer Opt-In UI, Partial Rule-Based Override Layers & Mouth-Only Dialogue Channel

## Background

The Werkschaft Companion's 3D avatar stage already runs a deterministic,
zero-token rule engine (`dashboard-companion-builtins.js`,
`dashboard-companion-scenarios.js`) for ambient posture, gaze, typing/thinking
states, and urgent alerts (`ask.open` priority 65, `session.error` priority 70,
`user.drag` priority 100), with an optional lightweight Puppeteer (`agent`
director) layered on top (`dashboard.companion_director`, defaulting to
`"rules"` in `agents-plugin/dashboard-config-manifest.json#L105-L114`).

In practice, four architectural and UX issues make Puppeteer behavior feel
jarring and its Settings posture opaque:

1. **Dialogue (`quip`) is coupled to the single animation slot:**
   `dashboard-companion-stage-signals.js#L518-L548` drives both `S.quipCtrl`
   (speech bubble) and `S.rig.startSpeech`/`stopSpeech` (VRM viseme lip-sync)
   from `next.quip` on `S.runner`'s single `playing` beat, and `command()`
   (`dashboard-companion-stage-signals.js#L295-L339`) routes even a `quip`-only
   command through `S.runner.direct(...)` (`dashboard-companion-scenarios.js#L136-L142`).
   Speaking therefore hijacks the full animation slot (replacing posture and
   gaze), and any subsequent non-quip command or beat expiry immediately calls
   `S.quipCtrl.hide()` + `S.rig.stopSpeech()`, cutting off speech mid-utterance.
   Meanwhile `companionCommandHub` (`agents-plugin-tool/internal/wsdashboard/companion_command.go#L45-L77`)
   retains only a single latest serialized command payload, so a rapid
   follow-up motion command can overwrite an undelivered quip for a lagging SSE
   stream.
2. **Partial Puppeteer overrides clobber live rule-based posture & gaze:**
   When a `companion-command` omits `scenario`, `directedCommand`
   (`dashboard-companion-scenarios.js#L257-L288`, specifically `#L286`) expands
   `[{ ...passive.idle, ms: ttl }]` (`pose: "stand"`, `expression: "idle"`,
   `gaze: "cursor"`, `#L15`), and `animate()` (`dashboard-companion-stage.js#L527-L529`)
   substitutes `playing.beat` wholesale in place of `passive`. A partial
   override such as `{ expression: "happy" }` or `{ fx: "sparkle" }` resets
   active `typing`, `thinking`, `user_typing`, or `permission` posture and gaze
   back to `stand` + `cursor`.
3. **Priority gaps around drag and urgent rule alerts:**
   `S.runner.direct` (`dashboard-companion-scenarios.js#L136-L142`) stamps
   `directedPriority = 99` (`#L10`) but overwrites `playing` unconditionally
   without checking `playing?.entry.priority`, allowing Puppeteer commands to
   clobber `drag_dangle` (`priority: 100`, `dashboard-companion-builtins.js#L48-L55`).
   Conversely, while a routine Puppeteer override (`priority: 99`) holds for up
   to `15s` (`directedTTL.max`, `#L11`), `fire()` (`#L86-L109`, gate at `#L97`) drops urgent
   rule-based alerts `gloom_fail` (`session.error`, `priority: 70`,
   `dashboard-companion-builtins.js#L56-L65`) and `attention_point`
   (`ask.open`, `priority: 65`, `#L27-L38`).
4. **Opaque Settings copy & unconditional Brain prompt wording:**
   `dashboard.companion_director` (`dashboard-settings-catalog.json#L83`,
   `dashboard-settings-companion.js#L8-L16,L387-L421`) presents an opaque
   "director" choice rather than clearly framing Puppeteer as an **opt-in**
   layer over built-in rules, and `companionBrainHeadBody`
   (`agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go#L46-L48`)
   states that a Puppeteer drives the 3D avatar stage whenever the stage is
   active, even when Puppeteer is turned off (`"rules"`): the sentence is
   conditioned only on the avatar stage, not on `dashboard.companion_director`.

## Decisions

Scope settled under **`(19)=a` (2026-11-30)**; later owner confirmations
and autonomous implementation clarifications are identified below:

- **Reuse `dashboard.companion_director` — Compatibility Tier: `T0 transparent` (patch-release eligible):**
  - Keep the existing global-only key `dashboard.companion_director` (`"rules"`
    default = Puppeteer OFF / `"agent"` = Puppeteer ON) declared at
    `agents-plugin/dashboard-config-manifest.json#L105-L114` (mirrored in
    `agents-plugin-wsflow/dashboard-config-manifest.json`) and wired at
    `agents-plugin-tool/internal/wsdashboard/companion_config.go#L24,L70-L79,L112-L119`.
  - Keep existing `enabled_when` coupling for
    `dashboard.companion_agent_cooldown_seconds` and
    `dashboard.companion_agent_hourly_cap`
    (`dashboard-settings-catalog.json#L91-L92`) and `261130-feat-ws-companion-three-tier-activation`
    avatar-tier gating untouched.
  - *T0 proof:* Zero new config keys, zero on-disk `config.json` or Soul/Episodes
    store schema changes, and zero breaking changes to `CompanionCommand`
    (`agents-plugin-tool/internal/wsdashboard/companion_command.go#L19-L35,L100-L163`)
    or `CompanionConfig` (`companion_config.go#L112-L139`). Old binaries
    continue reading/writing `dashboard.companion_director` (`"rules" | "agent"`)
    and SSE `"companion-command"` payloads verbatim with zero warnings or data
    loss.
  - *Rejected:* Introducing a new boolean `dashboard.companion_puppeteer_enabled`
    key (redundant with `dashboard.companion_director` and forces extra
    legacy-mirror complexity for no behavioral gain).

- **Independent dialogue (`quip`) channel — mouth-only override:**
  - Decouple `quip` speech bubble (`S.quipCtrl`) and VRM viseme lip-sync
    (`S.rig.startSpeech` / `S.rig.stopSpeech`) out of `setBeat()`
    (`dashboard-companion-stage-signals.js#L518-L548`) and `S.runner`'s single
    `playing` animation slot (`dashboard-companion-scenarios.js#L47-L160`).
  - Give dialogue/quip its own independent state and TTL (`quipUntil`, bounded
    by `ttl_ms` clamped to `1–15s` and speech duration estimate, ticked in
    `animate()` at `dashboard-companion-stage.js#L521-L529`, and cleared on
    `reset()` / `clearStage()`):
    - A `quip`-only command drives **only** mouth visemes (lip-sync) + speech
      bubble without calling `S.runner.direct()`, leaving body posture,
      gestures, gaze, eye expressions, and active rule-based rhythms completely
      untouched.
    - A command carrying both `quip` and visual fields routes `quip` to the
      independent dialogue channel and visual fields to the visual override
      layer, so a shorter visual beat or a subsequent non-quip command never
      wipes or cuts off an active utterance early.
  - Ensure `companionCommandHub` (`companion_command.go#L45-L77`) does not lose
    an undelivered quip when a non-quip command is published immediately after
    (preserving T0 wire format for SSE `"companion-command"` consumers).
  - Carry that retention through the per-stream consumer in `sse.go`
    (`commandSeq` / `sendCommand`, currently `#L642-L656,L827-L831`): drain
    retained original payloads oldest-to-newest after each stream's connect-time
    baseline, without replaying pre-connect commands, resequencing, or splitting
    mixed visual/quip commands into duplicate-sequence events. Keep cursors
    independent across streams and retain epoch, source, and freshness guards.
  - Centralize dialogue cleanup across dismissal, document-hidden, narrow or
    non-visible viewport, session switch, reset, clearStage, and dispose paths;
    clear deadline/text/utterance identity and stop speech immediately so a
    paused animation loop cannot resurrect an utterance. A newly accepted quip
    command with identical text is still a new utterance.

- **Partial Puppeteer override preserves live rule-based posture & gaze:**
  - Change `directedCommand` (`dashboard-companion-scenarios.js#L257-L288`,
    specifically `#L286`) so when `command.scenario` is omitted, the returned
    directed entry marks itself as a **partial override** carrying only the
    explicitly supplied visual fields (`expression`, `gesture`, `prop`, `fx`,
    `breakout`, plus optional explicit `pose`/`gaze` if ever supplied) instead
    of expanding `passive.idle` (`pose: "stand"`, `gaze: "cursor"`).
  - Composite partial directed overrides over the live rule-based base beat
    (active passive posture `typing` / `thinking` / `user_typing` /
    `permission` / `error` / phone-browse or underlying rule beat) inside
    `animate()` (`dashboard-companion-stage.js#L521-L529`), so every omitted
    channel falls through transparently to the rule engine. Full named
    `scenario` commands retain their scenario step choreography.
  - **Retained rule base (`(35)`, autonomous design-review clarification):**
    Keep the underlying active rule beat and its timeline separately from the
    sparse directed overlay, and tick that rule base independently during the
    overlay TTL. Replacing the runner's sole `playing` object and merging only
    over `passive` cannot meet the promised underlying-rule choreography.
    Preserve priority arbitration and full named-scenario choreography. Cache
    the effective composite and call `setBeat()` only when its effective
    channels/base change; allocating a new merged beat every frame must not
    reset `viewStart`, rerun `rig.view`, or keep idle animation active.
    *Rejected:* Keeping a single overwritten rule/directed slot and spreading
    only live passive fields under the override (loses active rule choreography).

- **Priority protection (drag safety & urgent rule alerts):**
  - Guard `S.runner.direct` (`dashboard-companion-scenarios.js#L136-L142`) so a
    Puppeteer override never overwrites an active higher-priority physical
    interaction (`playing && playing.entry.priority > overridePriority`,
    protecting `drag_dangle` at `priority: 100` in
    `dashboard-companion-builtins.js#L48-L55`).
  - Prevent routine Puppeteer visual overrides from suppressing urgent
    rule-based alerts (`gloom_fail` on `session.error` at `priority: 70` and
    `attention_point` on `ask.open` at `priority: 65`,
    `dashboard-companion-builtins.js#L27-L38,L56-L65`) during hold TTLs by
    lowering the routine directed priority from `99` into the unused `61-64`
    band (`directedPriority = 62`, `dashboard-companion-scenarios.js#L10`)
    — `(20)`, confirmed 2026-11-30 (lead whiteboard `(33)`):
    - The existing `fire()` gate (`(playing?.entry.priority ?? -Infinity) <=
      choice.priority`, `dashboard-companion-scenarios.js#L97`) then lets
      `attention_point` (65), `gloom_fail` (70) and `drag_dangle` (100) preempt
      a directed hold, while every built-in at `<= 60` (`celebrate_done` 60,
      `subagent_return` 56, `working_tatata` 10, `idle_roam` 5, ...) still
      yields to it. No built-in scenario uses `61-64`.
    - The same constant feeds the `direct()` guard above: a directed visual
      arriving while an urgent alert or `drag_dangle` plays is dropped, while
      its `quip` still reaches the independent dialogue channel.
    - **Admission before effects (`(34)`, autonomous design-review clarification):**
      Separate epoch/sequence freshness admission from visual acceptance. Admit
      or reject a visual override before reflex phone-hold updates, `phoneWake`,
      `triggerGesture`, `triggerBreakout`, or pending-gesture mutations; guarding
      only the later `runner.direct()` call leaves rejected visual effects
      running. Fresh rejected visuals still advance deduplication state and
      deliver their quip independently. Preserve existing additive mood behavior.
      *Rejected:* A runner-only guard (protects the slot while allowing physical
      side effects before the guard).
    - Supersedes the 2026-11-22 rule from 114721b4 ("a directed beat has
      priority 99, so every rules scenario yields except drag_dangle"); the
      comment at `dashboard-companion-scenarios.js#L8-L9` is rewritten to the
      new band.
    - *Rejected:* A dedicated urgent-preempts-directed arbitration rule
      keeping `directedPriority = 99` (needs new preemption code where a
      one-constant change reuses the existing `fire()` gate).

- **Opt-in Puppeteer Settings UI & config-independent neutral Brain prompt:**
  - Reframe `dashboard.companion_director` in `dashboard-settings-catalog.json#L83`,
    `dashboard-settings-companion.js#L8-L16,L387-L421`, both
    `dashboard-config-manifest.json` files (ws + wsflow, regenerated via
    `generate-package-assets.py`), and all 11
    `agents-plugin-tool/internal/wsi18n/tables/*.json` locales (plus
    description digests/tests per `ai-docs/manuals/config-settings-ui.md`) so
    the control reads intuitively as an **opt-in Puppeteer mode**:
    `"rules"` = Rules only (Puppeteer off, default) vs `"agent"` = Rules +
    Puppeteer override & dialogue.
  - Update `companionBrainHeadBody`
    (`agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go#L46-L48`)
    to neutral conditional wording (e.g., built-in rules and, when enabled, a
    separate lightweight Puppeteer drive avatar expressions, gestures, phone
    posture, and stage reactions) while keeping `companionBrainHeadBody(sheet, lang)`
    strictly independent of config so `messenger <-> avatar` and
    `rules <-> agent` switches trigger zero `brainPromptObsolete` handoffs
    (accepting the one-time upgrade head-hash change).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin/hooks/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Zero extra disk I/O or background polling loops (`performance.md`); independent
  dialogue TTL ticks inside the existing `animate()` frame/idle loop in
  `dashboard-companion-stage.js` and keeps zero-cost idle/off guarantees intact.
- Go tests run on remote `w5090` only (`D:/sys_lock.sh remote w5090 run ...`);
  never run local `go test` on the office Windows PC.

## Prior Decisions

- 114721b4 (2026-11-22, commit): "A directed beat has priority 99, so every rules scenario yields except drag_dangle (100); without that the character would not hang from the pointer while dragged." — bearing: superseded by Decisions → Priority protection `(20)`
- 261122-feat-ws-companion-director (2026-11-22, Decisions): "A new `companion-command` rail-stream event carries `{sessionId, scenario?, expression?, gesture?, prop?, fx?, quip?, ttl_ms}`. It is broadcast; the shell acts only on the visible session's commands." — bearing: constrains
- 261130-feat-ws-companion-three-tier-activation (2026-11-30, Decisions): "Avatar-without-pack safety fallback: When level == avatar and pack == '', directorActive() returns false (zero Puppeteer LLM tokens), VRM runtime is not imported" — bearing: constrains
- 261128-feat-ws-companion-puppeteer-and-full-lead-messenger (2026-11-28, Decisions): "Puppeteer commands and tool calls carry an internal non-user origin tag (`source: \"puppeteer\"`), and `directorObserveRing`/`directorObserveSnapshot` ignore self-originated `companion-command` broadcasts" — bearing: constrains
- 775d2804 (2026-11-29, commit): "Stage quip playback starts/stops speech automatically across quip dismissal, narrow viewport hide, document.hidden, reset, and dispose" — bearing: constrains
- 1a4e77b7 (2026-11-29, commit): "the fingerprint drifts, so existing Brain prompts get a head swap with the tail preserved" — bearing: supports
- 8f4fcedc (2026-11-30, commit): "CompanionDirectorEnabled (companion_phone_daemon.go) had no callers and was removed instead of re-gated." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | dashboard-companion-scenarios.js, dashboard-companion-stage-signals.js, dashboard-companion-stage.js, dashboard-companion-quip.js (hide path), dashboard-settings-companion.js, dashboard-settings-catalog.json, both dashboard-config-manifest.json, 11 wsi18n tables, companion_command.go, sse.go (per-stream command drain), companion_brain_prompt.go |
| scope.surface | cross-module | JS shell assets, Go wsdashboard hub/SSE consumer and Brain prompt, plugin manifests (ws and wsflow), wsi18n tables, Settings UI; wire schema and config keys unchanged (T0) |
| scope.new_public_symbol | no | none; reuses dashboard.companion_director and the existing companion-command event |
| scope.new_type_contract | no | CompanionCommand and CompanionConfig unchanged; the partial-override marker on the directed entry is internal to dashboard-companion-scenarios.js |
| scope.test_surface | existing | frontend-companion.test.js, frontend-companion-reflex-quip.test.js, companion_puppeteer_test.go, companion_puppeteer_browser_test.go, companion_brain_prompt_test.go, companion_command_test.go, internal/mcp/settings_description_digest_test.go |
| complexity.reuse_points | confirmed | read directedCommand, runner.direct, fire, setBeat, command(), S.quipCtrl, S.rig.startSpeech/stopSpeech and passive beats in stage.js animate |
| complexity.side_effect_risk | high | changes directed-override layering, priority arbitration and quip lifecycle for every companion command; other quip hide and stopSpeech sites (stage-layout.js#L381-L385,L644-L648; stage-signals.js#L433-L434; stage.js#L330,L686) and C.reflex.onCommand must stay consistent |
| risk.correctness | high | new quipUntil timer and partial-override compositing in animate must handle reset, clearStage, session switch, hidden and narrow-viewport paths without leaking speech or stale beats |
| risk.fit | moderate | the Settings opt-in relabel reuses the existing enum and enabled_when coupling; ticket anchors had drifted by 2 to 8 lines, and the Brain head rewording must rebase against 261130-feat-ws-dashboard-chat-message-split-tag |
| risk.test | moderate | needs new JS behavioral cases plus Go tests only on remote w5090; the digest fixture in internal/mcp must be regenerated for the changed description |
| risk.security_or_contract | moderate | T0 wire and config claimed but the Brain head hash changes once on upgrade (accepted) and the hub change must keep the SSE payload verbatim |

## Phases

### Phase 1: Layered Puppeteer Override, Mouth-Only Dialogue Channel & Opt-In Settings UI

Implement the `(19)=a` Puppeteer layering, dialogue isolation, priority
protection, Settings opt-in UX, and neutral Brain prompt wording while keeping
everything strictly `T0 transparent`.

#### Deliverables

1. **Independent Dialogue (`quip`) Channel & Hub Preservation (JS + Go):**
   - Extract `quip` bubble (`S.quipCtrl`) and VRM viseme lip-sync
     (`S.rig.startSpeech` / `S.rig.stopSpeech`) out of `setBeat()`
     (`dashboard-companion-stage-signals.js#L518-L548`) into an independent
     dialogue state with its own TTL (`quipUntil`), updated on incoming
     `companion-command` (`#L295-L339`), expired cleanly in `animate()`
     (`dashboard-companion-stage.js#L521-L529`), and cleared on `reset()` /
     `clearStage()`, with the same cleanup on dismissal, document-hidden,
     narrow/non-visible viewport, session switch, and dispose. Clear independent
     deadline/text/utterance identity and stop speech before the loop pauses.
     Treat identical text on a new accepted command as a new utterance.
   - Ensure a `quip`-only command triggers **only** mouth lip-sync + speech
     bubble with zero `S.runner.direct()` call (leaving posture, gestures,
     gaze, eyes, and rule scenarios untouched), and ensure a subsequent
     non-quip command or shorter visual override expiry never prematurely hides
     or silences an active utterance.
   - Review and harden `companionCommandHub`
     (`agents-plugin-tool/internal/wsdashboard/companion_command.go#L45-L77`)
     so a follow-up non-quip command does not silently swallow an undelivered
     quip on lagging SSE streams without altering the T0 wire schema. Update
     the `commandSeq` / `sendCommand` consumer in `sse.go#L642-L656,L827-L831`
     to drain retained original payloads in publication order with independent
     per-stream cursors and connect-time baselines; preserve epoch/sequence,
     source, and no-pre-connect-replay behavior without duplicate-sequence splits.

2. **Partial Puppeteer Override Compositing & Priority Protection (JS):**
   - Update `directedCommand` (`dashboard-companion-scenarios.js#L257-L288`) so
     commands without `scenario` emit a sparse partial override patch instead
     of expanding `passive.idle` (`#L286`), and composite partial overrides
     over the live passive/rule beat in `dashboard-companion-stage.js#L521-L529`
     so omitted channels (`pose`, `gaze`, `gesture`, `expression`, `fx`) fall
     through to the active rule-based posture/beat. Retain and tick the active
     rule base separately from the sparse directed overlay rather than replacing
     the sole rule `playing` slot. Keep full named-scenario choreography and
     priority arbitration intact; recompute the effective composite only when
     its inputs change so `setBeat()` is not invoked on every unchanged frame.
   - Guard `S.runner.direct` (`dashboard-companion-scenarios.js#L136-L142`)
     against overwriting higher-priority active interactions (`drag_dangle`
     `priority: 100`). Perform visual admission before reflex phone-hold,
     phoneWake, gesture, breakout, and pending-gesture side effects; keep fresh
     epoch/sequence deduplication and independent quip delivery even when the
     visual is rejected, and preserve existing additive mood behavior.
   - Lower `directedPriority` (`dashboard-companion-scenarios.js#L10`) from
     `99` to `62` in the `61-64` band and rewrite the `#L8-L9` comment,
     so urgent rule alerts (`session.error` 70, `ask.open` 65) surface during
     Puppeteer hold TTLs through the existing `fire()` gate while routine
     Puppeteer overrides still layer over ambient/normal beats (`<= 60`) and
     never override `drag_dangle` (100).

3. **Opt-In Puppeteer Settings UI, Manifests, i18n & Neutral Brain Prompt (JS + JSON + Go):**
   - Update `dashboard.companion_director` presentation in
     `dashboard-settings-catalog.json#L83`, `dashboard-settings-companion.js`,
     both `dashboard-config-manifest.json` files (`ws` and `wsflow`,
     regenerated via `generate-package-assets.py`), and all 11
     `agents-plugin-tool/internal/wsi18n/tables/*.json` locales (plus Settings
     description digests/tests per `ai-docs/manuals/config-settings-ui.md`) to
     clearly distinguish **"Rules only (Puppeteer off, default)"** vs
     **"Rules + Puppeteer override & dialogue"**, preserving `enabled_when`
     gating on cooldown/hourly-cap and `261130` 3-tier dimming.
   - Reword `companionBrainHeadBody`
     (`agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go#L46-L48`)
     to neutral conditional wording (`"when enabled"`) while keeping it
     independent of config (`(sheet, lang)` only).

#### Verification

- **Frontend unit/behavioral tests (`agents-plugin-tool/internal/wsdashboard/`):**
  - `quip`-only `companion-command` starts speech bubble + `startSpeech`
    without calling `S.runner.direct` or altering active `typing`/`thinking`
    posture or gaze.
  - Active `quip` survives a shorter visual override expiry and survives a
    subsequent non-quip `companion-command` until its own dialogue TTL expires,
    and clears cleanly on dismissal, hidden/narrow/non-visible state, session
    switch, `reset()` / `clearStage()`, and dispose without speech resurrection
    on resume; repeated identical text in a new accepted command speaks again.
  - Partial non-scenario `companion-command` (e.g. `{ expression: "happy" }` or
    `{ fx: "sparkle" }`) overlays only specified channels onto active rule
    posture/gaze (`typing`/`thinking`/`user_typing`) instead of reverting to
    `passive.idle` (`stand`/`cursor`). An active underlying rule choreography
    retains and advances its timeline during the sparse overlay; unchanged
    composite frames do not rerun `setBeat()`/`rig.view` or reset animation age.
  - `S.runner.direct` does not clobber active `drag_dangle` (`priority: 100`).
  - Urgent rule alerts (`session.error` 70, `ask.open` 65) preempt/surface
    cleanly during an active routine Puppeteer override TTL, while a normal
    rule beat (e.g. `celebrate_done` 60) still yields to it; a directed visual
    arriving during an urgent alert is dropped but its `quip` still plays.
    Rejecting visuals also suppresses phone-hold/phoneWake/gesture/breakout and
    pending-gesture side effects while advancing freshness/deduplication;
    duplicates remain rejected and existing additive mood behavior is preserved.
  - Settings UI renders the opt-in Puppeteer labels/choices for
    `dashboard.companion_director` with `enabled_when` intact across `rules`
    and `agent`.
- **Go unit, asset & i18n checks (Go tests on remote `w5090`):**
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` exits 0.
  - All 11 `internal/wsi18n/tables/*.json` locales pass keyset parity and
    Settings description digest checks.
  - `go test ./internal/wsdashboard ./internal/wsi18n ./internal/wspackage ./internal/mcp`
    passes (the Settings description digest fixture check
    `TestSettingsDescriptionsMatchTheLocaleReviewFixture` lives in
    `agents-plugin-tool/internal/mcp/settings_description_digest_test.go#L59`,
    not in `internal/wsi18n`), including `companion_command` / `companion_brain_prompt` tests
    verifying neutral wording and config-independent Brain head hash stability.
  - Command hub plus real SSE consumer tests publish a quip immediately followed
    by motion before a connected slow stream drains: original payloads arrive
    once in publication order with epoch/sequence/source intact. Check two
    streams with independent cursors, no pre-connect replay, and mixed commands
    without duplicate-sequence splitting; internal retention remains memory-only.

### Result (d42754562) - 2026-11-30

- Speech has its own lifetime and renders mouth visemes and an anchored bubble.
  Dismissal, reset, visibility loss, and disposal clear it through the same
  cleanup path. Each accepted quip starts a fresh utterance.
- Sparse visual commands preserve the live rule beat and its timeline. Priority
  62 lets urgent rules and dragging preempt routine direction. Rejected visuals
  retain sequence admission, dialogue, and additive mood. Explicit FX uses the
  directed clock while inherited FX uses the rule clock.
- The rail hub retains 64 original payloads in memory and assigns automatic
  sequence numbers in publication order. Streams drain from independent
  connect-time cursors. Existing command fields and settings values retain T0
  compatibility.
- The existing Settings choice and conditional controls use Puppeteer opt-in
  copy in all 11 locales. Both package manifests and the description digest
  match. The Brain head describes Puppeteer conditionally and retains the same
  fingerprint across level and director settings for a fixed persona and
  language.
- Lite review found immediate dismissal, explicit FX timing, and rejected
  sequence coverage gaps. Fixed all three in `47a64fa8f`. Chromium then found
  that the bubble showed before its anchor was ready. Fixed first paint in
  `d42754562`.

Verification on the authorized local macOS host:

- Focused Companion and Settings Node suites, all Companion Go tests, the
  command and Brain race checks, Windows-targeted vet, the daemon build, and
  the Chromium compact Messenger and VRM speech tests passed.
- Package-assets generation and `--check`, locale keyset parity, Settings
  description digest, source size limits, and the CSS constraint passed.
- Both required Node globs ran with `WS_PLAYWRIGHT_MODULE` unset. The branch
  reproduced the starting commit's four JS and fifteen CJS fixture failures.
- The full Go package command passed `wsi18n` and `wspackage`. The six
  `wsdashboard` fixture failures reproduced on the starting commit.
  `wsdashboard` and `mcp` exhausted the ten-minute package timeout.
  `TestBandRegionsSitAroundTheMessageBox` and
  `TestMetaClientDirectStdioEnsuresOnceThenRecoversOrFailsRecoverably` each
  passed in isolation after being active when their package timed out.
