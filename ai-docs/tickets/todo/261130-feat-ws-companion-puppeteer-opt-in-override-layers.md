---
title: "컴패니언 퍼페티어 옵트인 UI 직관화 및 룰 기반 부분 오버라이드·입 전용 대사 채널 분리"
parent: 261122-epic-werkschaft-lead-companion
related:
  261130-feat-ws-companion-three-tier-activation: 3-tier activation (off | messenger | avatar) and avatar-only Puppeteer gating
  261128-feat-ws-companion-puppeteer-and-full-lead-messenger: 3-tier Brain/Puppeteer/Reflex baseline and companion-command contract
  261129-research-companion-puppeteer-control-sheet: future Puppeteer Control Sheet & 2-axis FSM rework layered cleanly on avatar tier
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
   `dashboard-companion-stage-signals.js#L510-L526` drives both `S.quipCtrl`
   (speech bubble) and `S.rig.startSpeech`/`stopSpeech` (VRM viseme lip-sync)
   from `next.quip` on `S.runner`'s single `playing` beat, and `command()`
   (`dashboard-companion-stage-signals.js#L302-L328`) routes even a `quip`-only
   command through `S.runner.direct(...)` (`dashboard-companion-scenarios.js#L134-L140`).
   Speaking therefore hijacks the full animation slot (replacing posture and
   gaze), and any subsequent non-quip command or beat expiry immediately calls
   `S.quipCtrl.hide()` + `S.rig.stopSpeech()`, cutting off speech mid-utterance.
   Meanwhile `companionCommandHub` (`agents-plugin-tool/internal/wsdashboard/companion_command.go#L45-L77`)
   retains only a single latest serialized command payload, so a rapid
   follow-up motion command can overwrite an undelivered quip for a lagging SSE
   stream.
2. **Partial Puppeteer overrides clobber live rule-based posture & gaze:**
   When a `companion-command` omits `scenario`, `directedCommand`
   (`dashboard-companion-scenarios.js#L255-L286`, specifically `#L284`) expands
   `[{ ...passive.idle, ms: ttl }]` (`pose: "stand"`, `expression: "idle"`,
   `gaze: "cursor"`, `#L15`), and `animate()` (`dashboard-companion-stage.js#L515-L520`)
   substitutes `playing.beat` wholesale in place of `passive`. A partial
   override such as `{ expression: "happy" }` or `{ fx: "sparkle" }` resets
   active `typing`, `thinking`, `user_typing`, or `permission` posture and gaze
   back to `stand` + `cursor`.
3. **Priority gaps around drag and urgent rule alerts:**
   `S.runner.direct` (`dashboard-companion-scenarios.js#L134-L140`) stamps
   `directedPriority = 99` (`#L10`) but overwrites `playing` unconditionally
   without checking `playing?.entry.priority`, allowing Puppeteer commands to
   clobber `drag_dangle` (`priority: 100`, `dashboard-companion-builtins.js#L48-L55`).
   Conversely, while a routine Puppeteer override (`priority: 99`) holds for up
   to `15s` (`directedTTL.max`, `#L11`), `fire()` (`#L94-L100`) drops urgent
   rule-based alerts `gloom_fail` (`session.error`, `priority: 70`,
   `dashboard-companion-builtins.js#L56-L65`) and `attention_point`
   (`ask.open`, `priority: 65`, `#L27-L38`).
4. **Opaque Settings copy & unconditional Brain prompt wording:**
   `dashboard.companion_director` (`dashboard-settings-catalog.json#L83`,
   `dashboard-settings-companion.js#L8-L16,L387-L421`) presents an opaque
   "director" choice rather than clearly framing Puppeteer as an **opt-in**
   layer over built-in rules, and `companionBrainHeadBody`
   (`agents-plugin-tool/internal/wsdashboard/companion_brain_prompt.go#L46-L48`)
   states unconditionally that a Puppeteer drives the 3D avatar stage even when
   Puppeteer is turned off (`"rules"`).

## Decisions

Owner-settled under **`(19)=a` (2026-11-30)**:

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
    (`dashboard-companion-stage-signals.js#L510-L526`) and `S.runner`'s single
    `playing` animation slot (`dashboard-companion-scenarios.js#L109-L140`).
  - Give dialogue/quip its own independent state and TTL (`quipUntil`, bounded
    by `ttl_ms` clamped to `1–15s` and speech duration estimate, ticked in
    `animate()` at `dashboard-companion-stage.js#L515-L525`, and cleared on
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

- **Partial Puppeteer override preserves live rule-based posture & gaze:**
  - Change `directedCommand` (`dashboard-companion-scenarios.js#L255-L286`,
    specifically `#L284`) so when `command.scenario` is omitted, the returned
    directed entry marks itself as a **partial override** carrying only the
    explicitly supplied visual fields (`expression`, `gesture`, `prop`, `fx`,
    `breakout`, plus optional explicit `pose`/`gaze` if ever supplied) instead
    of expanding `passive.idle` (`pose: "stand"`, `gaze: "cursor"`).
  - Composite partial directed overrides over the live rule-based base beat
    (active passive posture `typing` / `thinking` / `user_typing` /
    `permission` / `error` / phone-browse or underlying rule beat) inside
    `animate()` (`dashboard-companion-stage.js#L515-L525`), so every omitted
    channel falls through transparently to the rule engine. Full named
    `scenario` commands retain their scenario step choreography.

- **Priority protection (drag safety & urgent rule alerts):**
  - Guard `S.runner.direct` (`dashboard-companion-scenarios.js#L134-L140`) so a
    Puppeteer override never overwrites an active higher-priority physical
    interaction (`playing && playing.entry.priority > overridePriority`,
    protecting `drag_dangle` at `priority: 100` in
    `dashboard-companion-builtins.js#L48-L55`).
  - Prevent routine Puppeteer visual overrides from suppressing urgent
    rule-based alerts (`gloom_fail` on `session.error` at `priority: 70` and
    `attention_point` on `ask.open` at `priority: 65`,
    `dashboard-companion-builtins.js#L27-L38,L56-L65`) during hold TTLs — e.g.,
    placing routine Puppeteer visual overrides at a priority above ambient /
    normal rule beats (`<= 60`, such as `celebrate_done` 60, `subagent_return`
    56, `working_tatata` 10, `idle_roam` 5) and below urgent alerts (`65`/`70`),
    or allowing urgent rule events to preempt routine directed overrides
    cleanly while keeping `drag_dangle` (`100`) strictly highest.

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

## Phases

### Phase 1: Layered Puppeteer Override, Mouth-Only Dialogue Channel & Opt-In Settings UI

Implement the `(19)=a` Puppeteer layering, dialogue isolation, priority
protection, Settings opt-in UX, and neutral Brain prompt wording while keeping
everything strictly `T0 transparent`.

#### Deliverables

1. **Independent Dialogue (`quip`) Channel & Hub Preservation (JS + Go):**
   - Extract `quip` bubble (`S.quipCtrl`) and VRM viseme lip-sync
     (`S.rig.startSpeech` / `S.rig.stopSpeech`) out of `setBeat()`
     (`dashboard-companion-stage-signals.js#L510-L526`) into an independent
     dialogue state with its own TTL (`quipUntil`), updated on incoming
     `companion-command` (`#L290-L329`), expired cleanly in `animate()`
     (`dashboard-companion-stage.js#L515-L525`), and cleared on `reset()` /
     `clearStage()`.
   - Ensure a `quip`-only command triggers **only** mouth lip-sync + speech
     bubble with zero `S.runner.direct()` call (leaving posture, gestures,
     gaze, eyes, and rule scenarios untouched), and ensure a subsequent
     non-quip command or shorter visual override expiry never prematurely hides
     or silences an active utterance.
   - Review and harden `companionCommandHub`
     (`agents-plugin-tool/internal/wsdashboard/companion_command.go#L45-L77`)
     so a follow-up non-quip command does not silently swallow an undelivered
     quip on lagging SSE streams without altering the T0 wire schema.

2. **Partial Puppeteer Override Compositing & Priority Protection (JS):**
   - Update `directedCommand` (`dashboard-companion-scenarios.js#L255-L286`) so
     commands without `scenario` emit a sparse partial override patch instead
     of expanding `passive.idle` (`#L284`), and composite partial overrides
     over the live passive/rule beat in `dashboard-companion-stage.js#L515-L525`
     so omitted channels (`pose`, `gaze`, `gesture`, `expression`, `fx`) fall
     through to the active rule-based posture/beat.
   - Guard `S.runner.direct` (`dashboard-companion-scenarios.js#L134-L140`)
     against overwriting higher-priority active interactions (`drag_dangle`
     `priority: 100`).
   - Adjust routine Puppeteer override priority / preemption rules in
     `dashboard-companion-scenarios.js` so urgent rule alerts (`session.error`
     70, `ask.open` 65) always surface during Puppeteer hold TTLs while routine
     Puppeteer overrides still layer cleanly over ambient/normal beats and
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
    and clears cleanly on `reset()` / `clearStage()`.
  - Partial non-scenario `companion-command` (e.g. `{ expression: "happy" }` or
    `{ fx: "sparkle" }`) overlays only specified channels onto active rule
    posture/gaze (`typing`/`thinking`/`user_typing`) instead of reverting to
    `passive.idle` (`stand`/`cursor`).
  - `S.runner.direct` does not clobber active `drag_dangle` (`priority: 100`).
  - Urgent rule alerts (`session.error` 70, `ask.open` 65) preempt/surface
    cleanly during an active routine Puppeteer override TTL.
  - Settings UI renders the opt-in Puppeteer labels/choices for
    `dashboard.companion_director` with `enabled_when` intact across `rules`
    and `agent`.
- **Go unit, asset & i18n checks (Go tests on remote `w5090`):**
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` exits 0.
  - All 11 `internal/wsi18n/tables/*.json` locales pass keyset parity and
    Settings description digest checks.
  - `go test ./internal/wsdashboard ./internal/wsi18n ./internal/wspackage`
    passes, including `companion_command` / `companion_brain_prompt` tests
    verifying neutral wording and config-independent Brain head hash stability.
