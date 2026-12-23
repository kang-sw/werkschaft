---
title: 컴패니언 아바타 상태 머신 자가 복구, 화면 복구 UI 및 프론트엔드 덤프 진단 보강
related:
  261207-bug-companion-state-machine-single-authority-and-transitions: prior single-authority transition contract this ticket extends
  261202-feat-ws-companion-sandbox-state-machine-and-optimize-skill: sandbox host/Worker foundation
  261201-feat-ws-companion-clip-v2-schema-evaluator-porting: clip-v2 layered mixer foundation
  261220-bug-clip-v2-phone-hide-eye-fade-and-outgoing-handoff-stage: most recent clip-v2 stage handoff fix
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 09e7b2d1e8097dc1
sage-review-completeness-reviewed: 09e7b2d1e8097dc1
completed: 2026-12-22
---

# Companion avatar state-machine self-recovery, stage recovery UI, and frontend dump diagnostics enrichment

## Background

Owner-reported incident (artifact not available during promotion; exact telemetry
and causal sequence below remain unverified):
`werkschaft-frontend-dump-20261222-165728.zip`, app `v0.56.0-dev` /
Electron 45.3.2, `hana` VRM pack: WebGL2 healthy (`lost: false`), 0 shell JS errors,
SSE connected, page visible, and the Three.js/VRM RAF loop still rendering
`animate.character` / `render.bounds` 13 s before the dump. During a 39 s window
(`16:22:02..16:22:41 KST`, alongside a 307.5 ms main-thread `FrameRequestCallback`
LoAF), the primary and default conductors hit the 250 ms stall watchdog and 5 ms
Worker self-time strikes (48.2 ms default; 11.6 ms / 36.2 ms hana within 263 ms),
causing 4-generation rapid respawn churn in 10 s, ending in
`static fallback, recovery exhausted: the sandbox Worker did not start within 2000 ms`
(2.168 s wall). The avatar then stayed permanently locked in
`attachment.mode = "static"` (VRM frozen in the classic idle/stand sentinel;
motions, expressions, and spawns dead) for **34 m 47 s**, despite
`recoverable: true`, `defaultPermanentFailure: false`, and **16 subsequent
`visibilitychange` events**.

Source-verified current failure paths (historical records include `e20a7752f` /
`e34f867b0`; complete pre-Dec-21 attribution remains unverified):

1. **Lifetime 2-attempt recovery budget with no replenishment.**
   `RECOVERY_DELAYS_MS = [1000, 4000]` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-state-machine.js:11`);
   `scheduleRecovery()` (:523-543) gives up once
   `att.recoveryCount >= RECOVERY_DELAYS_MS.length`, and nothing resets the count
   on healthy operation (only `scriptChanged` :918 and `engineChanged` :965 reset
   it). `syncVisibility()` (:197-207) pauses/resumes hosts but never retries a
   static-fallback attachment.
2. **One shared, untagged recovery-timer slot raced by primary recovery and
   `staticFallback`.** `staticFallback()` (:498-515) never clears a pending
   primary recovery timer (`clearRecoveryTimer()` exists at :517-521 but is not
   called there), which explains the `seq=11 -> seq=12` resurrection. The primary
   diagnostic path invokes `fallbackSandbox()` without an
   inter-generation quiet delay (:793-807); the recovery callback invokes it
   at :536 after the scheduled recovery delay (:523-541). Every generation tears
   down and re-navigates its sandbox iframe
   (`dropFrame()` `frame.remove()` in
   `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts:498-509`;
   `start()` creates a fresh frame at :547) under the fixed 2000 ms startup clock
   (:550-554).
3. **`retry()` does not fully reset recovery state.** `retry(packId)` (:981-991)
   early-returns on `run.defaultPermanentFailure` (:985) and preserves
   `recoveryCount`; Settings Retry does not replenish an exhausted automatic budget,
   and a permanent latch blocks restart (:981-991). No recovery UI exists on the
   stage surface itself.
4. **`animate()` has no exception guard before its trailing `schedule()`.**
   In `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js`,
   `animate()` (:763-859) ends with a bare `schedule()` (:858); any throw in the
   frame body (layout, beat composition, character placement) kills the RAF
   chain silently — a latent freeze path on the same surface.
5. **The frontend dump cannot diagnose this class of failure.** `companionOf()`
   (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect.js:304-312`)
   emits only `status`, `updateActive`, and depth-compacted `diagnostics()`: no
   `rig.debugState()`, no clip-v2 `layered-mixer` state, no stage RAF/lease/mixer
   state, no host/update-host internals (`generationId` / `strikes` / `paused` /
   `lastAckAgeMs`), and no fault/recovery history. `KEY_SELECTORS` (:25) still
   queries the non-existent `#companion-stage`.

Decisions (6545)-(6553) are Owner-confirmed, including the (6552) correction
to a <= 230 px narrow-label threshold and the (6546) primary/default fallback
distinction. Items (6555)-(6559) are settled.

## Decisions

### (6545) One 3-axis ticket

A single ticket covers (a) recovery/watchdog hardening, (b) the stage-surface
recovery pill UI, and (c) frontend dump diagnostics enrichment, delivered as
three sequential phases (6551).

Rejected: a minimal recovery-only ticket omitting dump enrichment; closing the
incident as diagnosis-only with no code change.

### (6546) Fault classification, backoff, healthy replenishment, and visibility retry

Constants today live in `agents-plugin-tool/frontend/src/lib/companion-state-machine/types.ts`
(`SELF_BUDGET_MS = 5` :334, `INIT_TIMEOUT_MS = 200` :339,
`BRIDGE_STARTUP_TIMEOUT_MS = 2000` :346, `HARD_STALL_MS = 250` :348,
`STRIKE_LIMIT = 3` :349, `SCRIPT_MAX_BYTES = 65536` :356). Reclassify faults:

- **Timing-pressure / transient faults (auto-recoverable):** `HARD_STALL_MS`
  (250 ms stall), `BRIDGE_STARTUP_TIMEOUT_MS` (adaptive cold-start timeout,
  (6549)), script fetch failure, and `STRIKE_LIMIT` — 3 consecutive >5 ms Worker
  self-time strikes can trip in 150 ms of update-loop time under Windows CPU
  preemption/GC, so a strike-out is timing pressure, not a dead script. (Today
  `strike()` in `host.ts:578-582` falls back with `recoverable = false`; this
  decision reverses that.)
  - Exponential backoff schedule: `[1000, 4000, 15000, 60000]` ms (1 s, 4 s,
    15 s, 60 s), replacing `RECOVERY_DELAYS_MS = [1000, 4000]`.
  - Rolling rate cap: max **6** automatic recovery generations per
    **10-minute** sliding window; hitting the cap stops the storm loop cleanly
    into the recoverable `static` fallback.
  - Healthy steady-state replenishment: after **30 seconds** of continuous
    clean operation (ready host receiving clean acks / applied mixer state
    without faults or strikes), reset the recovery backoff index and the
    transient budget counter to `0`. The healthy-apply hook already exists in
    shape: primary mixer-state apply clears the recovery timer
    (`dashboard-companion-state-machine.js:820`).
  - Visibility-change auto-retry: when locked in recoverable `static` fallback
    (`!defaultPermanentFailure`, non-deterministic fault) and the document
    transitions to `visible`, trigger **1** automatic retry if `>= 15 seconds`
    cooldown has elapsed since the last recovery attempt. This is the direct
    fix for the incident's 34 m 47 s lock across 16 visibility events.
- **Deterministic script faults (manual-only — never auto-retried):** syntax
  error, script load error, `INIT_TIMEOUT_MS` (200 ms), protocol/clone/intent
  validation failure, script oversize (`SCRIPT_MAX_BYTES`), bridge unavailable,
  default-conductor script-requested fallback (`state?.fallback` in
  `defaultMode`, already permanent at dashboard-companion-state-machine.js:694
  / :815). These latch the
  permanent/manual-only state immediately until an explicit user Retry, builtin
  toggle (`engineChanged`), script etag change (`scriptChanged`), or pack
  switch.
- **Primary script-requested fallback is not a fault:** preserve the reversible
  temporary handoff to the default conductor. The primary stays eligible and the
  next clean primary output reclaims authority; no fault-recovery budget is
  consumed. This preserves dashboard-companion-state-machine.js:812-827,
  update-host.test.ts:78-87, and e34f867b0e4. Retain the reversible handoff
  regression test. Only the default conductor requesting fallback is manual-only.

Rejected: treating primary script-requested handoff as permanent/manual-only;
classifying the 3-strike burst as permanent manual-only; keeping the
fixed `[1s, 4s]` lifetime cap with only a reset and visibility retry added.

### (6547) Stage recovery pill click semantics and Settings Retry alignment

- The pill renders **only** when auto-recovery has stopped and the companion is
  locked in `static` fallback (both transient-exhausted and deterministic-fault
  locks; hidden during normal operation and during silent background
  auto-recovery).
- Clicking the stage pill calls a **current-tab direct** `resetAndRetry()` on
  `WsCompanion.stateMachine` (no cross-tab BroadcastChannel broadcast that could
  disrupt healthy tabs; the existing `retry(packId)` at
  `dashboard-companion-state-machine.js:981` and its channel handler at :1001
  stay for Settings). `resetAndRetry()` clears `recoveryCount`, the backoff
  index, the rolling rate-cap window, pending timers, `packFailed`,
  `packReason`, `defaultFailed`, `defaultPermanentFailure`, `failureReason`, and
  the host failed-script cache for the active pack (`failed.set(...)` in
  `host.ts:531`), then immediately restarts the state machine, with brief
  retrying UI feedback until settled (6552).
- The existing Settings Companion Packs Retry path
  (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-companion-packs.js:502-506`,
  `smPost({ type: "retry", packId })` -> `retry` handler in
  `dashboard-companion-state-machine.js:1001`) is updated to perform the same
  full budget + permanent-latch reset (`resetAndRetry`), so Settings Retry works
  after budget exhaustion or permanent lock.

Rejected: a 2-stage "reconnecting..." pill during silent auto-recovery;
hover/quickmenu-only retry; broadcasting the stage pill retry across all tabs.

### (6548) Approved visual mockup reference

Approved mockup (committed at `92bff0692ae46ece6939975d3abd77dfd5c09d29`):
`ai-docs/assets/mockups/261222/companion-recovery-pill/index.html`.

Phase 2 verification MUST include a side-by-side visual comparison of a live
result capture (docked 220 px / 240 px with hover controls and unread bubble +
floating mode) against this mockup. Variant A geometry, colors/tokens, the
narrow-rail clamp, and interactive states are preserved literally (6552).

Rejected: implementing the pill from prose alone without the approved mockup.

### (6549) Watchdog, timer ownership, Worker boot, and RAF guard hardening

- **Single-owner generation-tagged recovery timer:** cancel pending recovery
  timers on `staticFallback()`, `stop()`, `start()`, `resetAndRetry()`, and
  healthy primary mixer apply; tag callbacks with an attachment/recovery
  generation token so stale callbacks are always no-ops. (Today one shared
  `att.recoveryTimer` slot — `clearRecoveryTimer` :517-521, `scheduleRecovery`
  :523-543 — is raced by both owners; see Background root cause 2.)
- **Minimum 300 ms inter-generation quiet spacing:** at least `300ms` quiet
  delay between tearing down a failed host/Worker and spawning the next fallback
  or recovery generation, eliminating synchronous zero-delay `fallbackSandbox`
  churn.
- **Adaptive cold-start Worker boot timeout:** keep `HARD_STALL_MS = 250ms`
  strict for active runtime calls; scale `BRIDGE_STARTUP_TIMEOUT_MS`
  adaptively from the `2000ms` base by `+1000ms` per consecutive startup timeout
  up to the `5000ms` cap, resetting to `2000ms` on successful `booted` (the
  `booted` transition is `onBooted()` in `host.ts:568-576`).
- **Bridge iframe reuse with safe fallback:** reuse the opaque-origin sandbox
  bridge iframe across generations when responsive. This is safe by
  construction: the bridge
  (`agents-plugin-tool/frontend/src/companion-state-machine-bridge.ts`) already
  terminates the old Worker, revokes its Blob URL, and spawns a fresh classic
  Worker per `init` (`stop()` :39-44, `start()` :46-53), and `host.ts`
  authenticates by frame window + generation ID (`host.ts:658`
  `source !== frame.window`; header comment :9). Tear down and recreate a fresh
  iframe whenever the bridge itself is unresponsive or fails handshake. (Today
  `dropFrame()` removes the iframe on every generation, `host.ts:498-509`.)
- **`animate()` RAF exception guard:** wrap the `animate()` body in
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage.js`
  (`animate()` :763-859, trailing `schedule()` :858) in `try/catch` (logging
  once per consecutive error streak into the console capture ring) and
  reschedule via the existing `idleTimer` path with exponential backoff
  (`0 -> 50 -> 250 -> 1000ms` cap, resetting on first clean frame), guarding the
  catch-path reschedule call itself. `schedule()` (:861+) already funnels
  through `S.frame` / `S.idleTimer` (`idleTimer: 0` at :261).

Rejected: shared untagged recovery timer slot; zero-delay fallback respawn;
relaxing the 250 ms active-call stall budget; tearing down and re-navigating the
iframe on every generation; unguarded `animate()`.

### (6550) Frontend dump diagnostics enrichment and DOM selector fix

Keep schema `werkschaft.frontend-dump.v1` (T0 additive; emitted at
`dashboard-frontend-dump-collect.js:373`, Go route byte-opaque) and keep the
total companion snapshot strictly `< 10 KB` (vs the 48 MiB dump limit,
`MAX_BYTES = 48 * 1024 * 1024` in `dashboard-frontend-dump-core.js:12`),
strictly whitelisted, with zero PII / `sessionId` / raw `scriptText` / hex
`etag` / live objects / replay queue `run.recent`. Four additive companion
diagnostic sections, with derivations from verified sources:

1. `stage` — stage RAF/lease/mixer snapshot (today `companionOf()` :304-312 has
   none of this; stage internals: `S.frame`, `S.idleTimer`,
   `S.lastVrmRenderAt` initialized `-Infinity` at
   `dashboard-companion-stage.js:268`, `stageLease` registered :509-541):

```json
{
  "stage": {
    "frameActive": true,
    "idleTimerActive": false,
    "lastVrmRenderAt": 0,
    "lastVrmRenderAgeMs": 0,
    "leaseActive": true,
    "hasMixerState": true,
    "mixerSeq": 0,
    "hasBaseClip": true
  }
}
```

   (`lastVrmRenderAgeMs` is `null` while `lastVrmRenderAt` is still the
   `-Infinity` sentinel; `mixerSeq` is the sequence of the last applied mixer
   update tracked at the apply site — `MixerState` itself
   (`types.ts:64-73`) has no top-level `seq`; `hasBaseClip` is
   `mixerState.base != null`, `types.ts:67`.)

2. `rig` — whitelisted subset of `rig.debugState()`. All whitelisted fields are
   verified present in
   `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-vrm.js:847-896`
   (`pose`/`gesture`/`expression` from `S.activePose`/`activeGesture`/
   `activeExpression`, `activeClip` from `clipRt.getState()`, `layers`,
   `mixerFault`, `contextLost`, `paused`, `framesRendered`), plus the clip-v2 /
   `layered-mixer` serializable lane summary (`LayeredMixerState` shape at
   `agents-plugin-tool/frontend/src/lib/companion-clip-v2/layered-mixer.ts:48-58`;
   live `player-slot` objects on internal lanes must never be dumped):

```json
{
  "rig": {
    "pose": "",
    "gesture": "",
    "expression": "",
    "activeClip": null,
    "layers": [],
    "mixerFault": null,
    "contextLost": false,
    "paused": false,
    "framesRendered": 0,
    "mixer": {
      "schema": "clip-v2",
      "isSentinel": false,
      "base": null,
      "overlays": []
    }
  }
}
```

   (`isSentinel` derives from the rig's `activeSentinel` field,
   `dashboard-companion-vrm.js:863`.)

3. `conductor` — bounded read-only snapshot from host/update-host, rebuilt into
   the served `companion-state-machine.mjs` bundle (source entry
   `agents-plugin-tool/frontend/src/companion-state-machine.ts`, re-exporting
   `lib/companion-state-machine/index.ts` + `host.ts`; the classic bundle
   imports `/s/companion-state-machine.mjs` at
   `dashboard-companion-state-machine.js:262`). Today neither closure exposes
   this: `host.state()` (`host.ts:288-292`) returns only the `SandboxState`
   union, and update-host internals `paused` (:93 in
   `agents-plugin-tool/frontend/src/lib/companion-state-machine/update-host.ts`),
   `pendingAck` (:100), `pendingUpdates` (:97), and
   `ticker.lastAckAt` (:45) are closure-private. A new read-only accessor on
   both is required:

```json
{
  "conductor": {
    "generationId": 0,
    "strikes": 0,
    "paused": false,
    "inflight": false,
    "pendingUpdatesCount": 0,
    "pendingAck": false,
    "lastAckAgeMs": 0,
    "startupBudgetMs": 2000
  }
}
```

4. `history` — bounded ring buffer (cap **16** entries) in
   `dashboard-companion-state-machine.js` recording faults, fallbacks, timer
   arm/fire/cancel, visibility retry, and manual reset-and-retry:

```json
{
  "history": [
    {
      "atMs": 0,
      "kind": "",
      "target": "",
      "reason": "",
      "recoverable": false,
      "recoveryCount": 0,
      "action": ""
    }
  ]
}
```

5. Selector fix: correct the stale `#companion-stage` in `KEY_SELECTORS`
   (`dashboard-frontend-dump-collect.js:25`) to match real companion elements:
   `.ws-companion` (`dashboard-companion.css:28`) and `#rail-companion-slot`
   (queried throughout
   `agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-stage-layout.js`,
   e.g. :223).

Rejected: unwhitelisted `rig.debugState()` dump (~170 KB bound); dumping
`run.recent` or raw script/session identifiers; bumping the dump schema
version.

### (6551) Compatibility, i18n, and phase delivery

- **Compatibility tier: T0 (transparent).** Additive keys in
  `werkschaft.frontend-dump.v1` (Go route byte-opaque) and optional
  `resetAndRetry` / BroadcastChannel message handling (unknown message types
  ignored). Append a concrete source-backed T0 scenario row to
  `ai-docs/manuals/release-compatibility.md` as a Phase 3 landing deliverable.
- **i18n:** add new stage pill / narrow label / retrying / tooltip keys across
  **all 11 `wsi18n` locale tables** (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`,
  `pt-BR`, `ru`, `zh-Hans`, `zh-Hant` under
  `agents-plugin-tool/internal/wsi18n/tables/`, swept by `keys_test.go`).
- **3 sequential phases:**
  - **Phase 1:** recovery state machine (`resetAndRetry`, fault taxonomy,
    `[1, 4, 15, 60]s` backoff, `6/10m` cap, `30s` healthy reset, `15s`
    visibility retry), single-owner generation-tagged timer, `300ms` spacing,
    adaptive `2->5s` boot timeout + bridge iframe reuse, `animate()` try/catch
    backoff guard, TS/asset rebuild, deterministic unit tests.
  - **Phase 2:** stage-surface recovery pill UI (Variant A, (6552), (6553)),
    node-level DOM, bottom-left dock `>=58px` clamp + `<=230px` narrow label,
    floating bottom-center, `fdim` exclusion, hidden-character hide rule,
    `resetAndRetry` wiring for the stage pill + Settings retry, 11 `wsi18n`
    locale tables, CSS tokens per `dashboard-style.md`, targeted browser tests,
    and the side-by-side visual capture comparison against the approved mockup
    (6548).
  - **Phase 3:** frontend dump diagnostics enrichment (`stage`, whitelisted
    `rig` + `layered-mixer`, `conductor` read-only accessor across
    `companion-state-machine.mjs`, 16-entry fault/recovery `history` ring,
    `< 10 KB` size & PII/redaction tests, `.ws-companion` /
    `#rail-companion-slot` selector fix), TS/asset regen, dump
    unit/contract/route tests, and the source-backed T0 scenario row in
    `ai-docs/manuals/release-compatibility.md`.

Rejected: shipping the dump additions as a schema-version bump (see (6550));
splitting dump enrichment into a follow-up ticket that leaves the incident
class undiagnosable.

### (6552) Approved UI placement — Variant A

Owner-confirmed correction: use <= 230 px consistently, preserving the literal
approved mockup query; verify 220/230/231/240 px rail-width boundaries.

26 px frosted tonal pill at the bottom of the foot zone: amber dot +
`상태 머신 멈춤` + flat `재시도`, left-clamped `>= 58px` in the docked rail slot to
clear the bottom-left `.ws-companion-dock` gear/remote buttons
(`dashboard-companion.css:76-88`; gear at :112), shortened `멈춤` label at
`<= 230px` rail width, bottom-center in floating mode. Literal mockup geometry
(`ai-docs/assets/mockups/261222/companion-recovery-pill/index.html`):

- shared pill: `border-radius:999px`, frosted background
  `color-mix(in srgb, var(--wb-card) 82%, transparent)`, `backdrop-filter: blur(8px)`,
  ring `inset 0 0 0 1.5px color-mix(in srgb, var(--wb-warn) 38%, transparent)` plus
  `--wb-shadow-hi`, font `600 12px/1 var(--wb-sans)`, amber dot 7 px
  (`--wb-warn: #e0a36c`), transition `opacity .28s ease, transform .28s ease`;
  `.leaving` state: `opacity:0; transform: translateY(6px); pointer-events:none`.
- docked pill: height `26px`, width `178px` (`--w`), positioned
  `left: max(58px, calc(50% - var(--w)/2)); bottom: 4px`, label flexes with
  ellipsis; retry button height `20px`, padding `0 9px`,
  `border-radius:999px`, wash background, weight `800`.
- floating pill: centered on the floater (`left: calc(50% - var(--w)/2)`,
  `bottom: -8px` in mockup coordinates).
- narrow rail: `@container (max-width: 230px)` shrinks `--w` to `140px` and
  hides the long label span, leaving only the shortened label (dock slot is
  240 px tall in the mockup; the slot footer convention is 58 px,
  `dashboard-companion-messenger-host.css:6`).
- busy/retrying state: pulsing dot, label `재시도 중…` in muted color; pill
  `title` carries the reason string (mockup `reason()`: transient lock and
  deterministic script-error variants are distinct tooltip texts).

Tokens are expressed through the dashboard CSS variables
(`--wb-card`, `--wb-warn`, `--wb-wash`, `--wb-shadow-hi`,
`--wb-primary` for `:focus-visible`) per `ai-docs/manuals/dashboard-style.md`;
the pill is node-level DOM inside the stage surface (`.ws-companion`), and must
join the `fdim` pointer-events exclusion list
(`:root[data-shell][data-fdim] ...` in `dashboard-companion.css:37-46`, alongside
`.ws-companion-dock`).

Rejected: Variant B bottom-right 24 px hover-expanding icon chip (mockup
`.chip` lines) — the label and retry affordance must be visible without hover.

### (6553) Hidden character rule

Hide the recovery pill while the character is hidden (keep the existing
`.ws-companion-restore-btn` only, `dashboard-companion.css:528`); show the pill
immediately on restore if still locked in static fallback.

Rejected: showing the recovery pill while the character is hidden.

### (6555) Fetch-versus-load classification boundary (technical; auto-confirmed)

Treat transport/HTTP/revision acquisition failures in fetchScript/fetchDefaultScript
as transient. Treat Worker script evaluation/import or initialization failure
after bytes arrive as deterministic, including syntax errors. Classify by stage
rather than matching ambiguous text such as "load failed": this preserves (6546)
without making the same fault both automatic and manual-only. Tests cover both
acquisition and execution paths in Phase 1.

Rejected: classifying every failure containing "load" as deterministic.

### (6556) Independent rolling-cap history (technical; auto-confirmed)

The 30 s healthy reset clears the transient/backoff counter, not timestamps of
automatic generations still inside the 10-minute window. Every automatic entry
point, including visibility retry, checks the same rolling cap. Window entries
expire by age; explicit resetAndRetry clears the window per (6547). Phase 1
verification must prove repeated healthy resets and visibility transitions cannot
bypass 6/10m. Preserve independent rolling history over resetting both counters
together because otherwise the confirmed rolling cap is not a rolling cap.

Rejected: clearing rolling history after 30 s healthy operation.

### (6557) Startup counter ownership (technical; auto-confirmed)

Keep consecutive startup-timeout state on the attachment, separately for primary
and default conductor targets, and pass the current budget into each replacement
host. Preserve it across host-object replacement; reset the relevant target on
booted and clear it on explicit resetAndRetry, revision change, or attachment
replacement. Phase 1 tests create new host objects between timeout attempts and
assert 2000/3000/4000/5000 ms budgets and reset. Attachment ownership over a
host-local counter is necessary because existing fallback/recovery creates new
host instances (dashboard-companion-state-machine.js:684).

Rejected: storing the only counter on the discarded SandboxHost instance.

### (6558) Safe diagnostic serialization (technical; auto-confirmed)

Unavailable or non-finite timestamps and ages serialize as null, including
lastVrmRenderAt before the first render. Build every new diagnostic section from
primitive allowlisted fields. Use bounded internal codes for history kind,
target, reason and action; never copy raw exception, script, URL, or host reason
strings. User-authored labels/identifiers in rig/mixer summaries must be omitted
or replaced with fixed redacted markers; truncation alone does not satisfy zero
PII. Bound arrays and strings before serialization and enforce the total <10 KB
cap with deterministic reduction. Phase 3 tests include secrets in raw reason
strings, authored labels, oversized payloads, and the never-rendered sentinel.
Structured codes and nulls over truncated raw strings and non-finite numbers
preserve (6550)'s explicit whitelist, zero-PII, bounded JSON contract.

Rejected: forwarding arbitrary debugState strings or relying only on truncation.

### (6559) Slot-relative pill coordinates (technical; auto-confirmed)

Adapt the mockup's slot-sized coordinate system to the viewport-sized
.ws-companion node using existing --companion-slot-left/top/width/height values
(dashboard-companion-stage-layout.js:119-124). A slot-sized wrapper or a
slot-width-driven label class must apply the <=230 px threshold to the actual
rail slot rather than viewport width. Preserve approved geometry and mockup
unchanged; Phase 2 verifies actual rail widths 220/230/231/240 px. Slot-relative
positioning over direct viewport-relative placement preserves the confirmed
visual contract on the real mounted stage (dashboard-companion.css:28-33).

Rejected: applying the slot mockup's percentage positions or narrow-label
container query directly against the viewport-sized stage.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

Applicable manuals (AGENTS.md Implementation Conventions rows covering the
edited paths):

- `ai-docs/manuals/frontend-authoring.md` — covers
  `agents-plugin-tool/frontend/`,
  `agents-plugin-tool/internal/wsdashboard/assets/`, and
  `agents-plugin-tool/internal/wswhiteboard/assets/`. The frontend build writes
  `agents-plugin-tool/internal/wsdashboard/assets/generated/`
  (`agents-plugin-tool/frontend/build.mjs#L23-L29`);
  `agents-plugin-tool/internal/wsdashboard/generated_assets.go#L15-L23` embeds
  that directory and is not a generated output. Rebuilt modules are never
  hand-edited.
- `ai-docs/manuals/dashboard-style.md` — covers
  `agents-plugin-tool/internal/wsdashboard/assets/` and
  `ai-docs/assets/mockups/`; pill styling uses canonical dashboard tokens
  (6552), no ad-hoc colors.
- `ai-docs/manuals/live-ui-workflow.md` — covers the same frontend/dashboard
  asset paths and mockups. New `wsi18n` keys require a Go rebuild; asset-only
  edits can use the live-source loop. Trap 4 lists non-live surfaces
  (`ai-docs/manuals/live-ui-workflow.md#L94-L102`); generated modules are
  embedded by `agents-plugin-tool/internal/wsdashboard/generated_assets.go#L15-L23`.
- `ai-docs/manuals/release-compatibility.md` — covers
  `agents-plugin-tool/internal/`; T0 grading per (6551), with the source-backed
  T0 scenario row in that manual as a Phase 3 landing deliverable.
- `ai-docs/manuals/testing.md` — covers `agents-plugin-tool/`; unified test
  wait criteria apply: zero new fixed sleeps or per-test timeout literals in
  Go/JS/TS/Playwright tests; deterministic fake-clock tests in the style of
  `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.test.ts`.
- `ai-docs/manuals/performance.md` — covers `agents-plugin-tool/`; bounded
  residency (16-entry history ring, rolling-window recovery state), the
  `< 10 KB` companion dump cap (6550), and zero extra hot-path file I/O.
- `ai-docs/manuals/config-settings-ui.md` — its paths row covers
  `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`,
  including `dashboard-settings-companion-packs.js`, the Settings Retry file
  touched in Phase 2. This ticket changes only the retry message semantics
  there (6547); no settings-catalog declaration changes.

Verification policy: fast frontend gates first; targeted
`-tags browser -run` only for the affected companion/dump browser tests —
never unfiltered browser suites.

## Prior Art

- `261207-bug-companion-state-machine-single-authority-and-transitions`
  (`.done/`) — single-authority attachment transitions this ticket extends.
- `261202-feat-ws-companion-sandbox-state-machine-and-optimize-skill`
  (`.done/`) — sandbox host/Worker foundation (`host.ts`, bridge).
- `261201-feat-ws-companion-clip-v2-schema-evaluator-porting` (`.done/`) —
  clip-v2 `layered-mixer` foundation used by the Phase 3 `rig.mixer` summary.
- `261220-bug-clip-v2-phone-hide-eye-fade-and-outgoing-handoff-stage`
  (`.done/`) — most recent clip-v2 stage behavior fix.
- Approved Variant A/B mockup:
  `ai-docs/assets/mockups/261222/companion-recovery-pill/index.html` (6552).

## Prior Decisions

- e34f867b0e4 (2026-12-13, commit): "applyMixer ignores emits while authority is 'static'." — bearing: constrains
- e20a7752f1e (2026-12-08, commit): "Keep automatic conductor retries capped at two per revision with 1s/4s cooldowns; healthy default frames must not cancel pending pack recovery." — bearing: constrains
- 261221-feat-companion-sm-ephemeral-memory (2026-12-21, commit): "pack wire contract unchanged from ready/, T0 transparent (at most T1 for guarded new packs on old hosts)." — bearing: constrains
- 261206-feat-companion-animgraph-montage-declarative-mixer (2026-12-06, commit): "Keep legacy runner arbitration and directed priority-62 commands while update scripts own declared layers, expression, and gaze; preserve procedural evaluator targets through pose ownership." — bearing: constrains

The two-attempt 1s/4s policy from e20a7752f1e is superseded by Owner-confirmed
(6546); the healthy-default-versus-primary-recovery distinction remains relevant.
The static-authority and opaque-origin/generation-authentication invariants remain.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phases 1–3: dashboard assets, frontend host/update-host/bridge, 11 locale tables, compatibility manual |
| scope.surface | cross-module | WsCompanion.stateMachine, SandboxHost, UpdateController, stage and dump collector |
| scope.new_public_symbol | yes | resetAndRetry on WsCompanion.stateMachine; new host/update-host accessor per (6547), (6550) |
| scope.new_type_contract | yes | Conductor diagnostic accessor and additive stage/rig/conductor/history dump shapes in (6550) |
| scope.test_surface | existing | frontend/src/lib/companion-state-machine/host.test.ts; internal/wsdashboard/testdata/frontend-dump.test.cjs and frontend-dump.browser.cjs under agents-plugin-tool/ |
| complexity.reuse_points | confirmed | Existing scheduleRecovery, idleTimer scheduling, bridge stop/start, rig.debugState and dump collector |
| complexity.side_effect_risk | high | Recovery scheduling and iframe lifetime changes affect active Worker ownership across fallback generations |
| risk.correctness | high | Stale callbacks, watchdog clocks, rate cap and healthy replenishment interact across primary/default hosts |
| risk.fit | moderate | Literal approved mockup and hidden-character/fdim rules constrain stage UI integration |
| risk.test | high | Fake-clock recovery matrices plus real bridge/Worker and docked/floating visual acceptance are required |
| risk.security_or_contract | high | Opaque-origin iframe reuse must preserve source/generation authentication; diagnostics must stay whitelisted and below 10 KB |

## Phases

### Phase 1: Recovery state machine and watchdog/RAF hardening

Rebuild the recovery core in
`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-state-machine.js`
(+ its TS source counterparts) per (6546) and (6549):

- Fault taxonomy: reclassify `STRIKE_LIMIT` strike-outs (and keep `HARD_STALL_MS`
  stalls, adaptive startup timeouts, script fetch failures) as transient
  auto-recoverable; latch deterministic faults (syntax/load/protocol/clone/
  intent validation, `INIT_TIMEOUT_MS`, `SCRIPT_MAX_BYTES` oversize, bridge
  unavailable, default-conductor script-requested `state?.fallback` in
  `defaultMode`) as manual-only per (6546). Preserve primary-script fallback
  as a reversible temporary handoff to the default conductor, outside the
  fault-recovery budget; next clean primary output reclaims authority.
- Backoff `[1000, 4000, 15000, 60000]` ms, rolling cap 6 automatic generations /
  10 min sliding window, 30 s healthy replenishment reset, and the 15 s-cooldown
  visibility retry from `syncVisibility()` (:197-207).
- `resetAndRetry()` (6547) clearing budget, backoff index, rate-cap window,
  timers, pack/default failure fields, and the active pack's host failed-script
  cache; returns the attachment to a fresh `start()`.
- Single-owner generation-tagged recovery timer: cancel on `staticFallback()`,
  `stop()`, `start()`, `resetAndRetry()`, and healthy primary mixer apply
  (:820); stale-tagged callbacks are no-ops. Minimum 300 ms inter-generation
  quiet spacing before any fallback/recovery spawn.
- Adaptive `BRIDGE_STARTUP_TIMEOUT_MS`: 2000 ms base, +1000 ms per consecutive
  startup timeout, 5000 ms cap, reset on `booted` (`host.ts` :
  550-554 deadline, :568-576 `onBooted`); `HARD_STALL_MS = 250` unchanged.
- Bridge iframe reuse: keep one opaque-origin iframe per host across
  generations when responsive (bridge spawns a fresh Worker per `init`,
  `companion-state-machine-bridge.ts:46-53`; host authenticates frame window +
  generation, `host.ts:658`); recreate the iframe only when the bridge is
  unresponsive or fails handshake (replacing per-generation `dropFrame()` /
  `createFrame` churn at `host.ts:498-509` / :547).
- `animate()` guard in `dashboard-companion-stage.js` (:763-859): `try/catch`
  around the frame body, one log per consecutive error streak into the console
  capture ring, catch-path reschedule through the `idleTimer` path with
  `0 -> 50 -> 250 -> 1000ms` backoff (cap), reset on first clean frame, and the
  catch-path reschedule call itself guarded.
- TS/asset rebuild for every touched TS source; deterministic unit tests
  (fake-clock host/state-machine tests in the `host.test.ts` style) covering:
  retained primary reversible handoff -> clean primary authority return without
  fault-budget consumption, default-conductor fallback -> manual-only latch,
  strike-out reclassification, backoff sequence + 6/10 min cap, 30 s healthy
  reset, 15 s visibility retry (including the incident shape: exhausted budget
  then visibility return), deterministic-fault latch immunity to visibility
  retry, stale-timer no-op after `staticFallback`, 300 ms spacing, adaptive
  startup budget growth/reset, iframe reuse vs recreate-on-unresponsive, and
  `animate()` throw -> backoff reschedule -> clean-frame reset.

Deferred to later phases: any stage-surface UI (Phase 2) and dump additions
(Phase 3). This phase changes no dump schema and no visible UI.

### Result (43f0e1109a) - 2026-12-22

Implemented attachment-owned recovery with one tagged timer, 300 ms quiet
spacing, 1/4/15/60 s delays, a six-attempt rolling ten-minute cap, and the
15 s visibility retry. Healthy operation resets backoff after 30 s while
retaining rolling timestamps. Manual reset clears both. Primary handoff stays
reversible. Startup budgets follow the target across host replacements, and
responsive bridge frames retain generation and source checks. The stage now
backs off after frame exceptions and stops retries on teardown.

Full review of 2c3f8e4533..7992e6e37a identified malformed mixer output on
the transient strike path. Repair 43f0e1109a latches validation faults on
the first rejection and exercises teardown inside a throwing frame.

Verified the 95-bundle rebuild, package asset check, frontend verify (4,949
TypeScript and 2,538 Node passes, three opt-in skips), 220 FSM tests, 96
focused dashboard tests, both Go static guards, and sandbox, stage, default
authority and memory browsers. The hidden-rail fixture now hides the rail as
an in-flight mixer state arrives to avoid asking a paused Worker for work.
One existing remote-chat size warning appeared during build. The sandbox
fixture logged four non-sandbox HTTP 500/503 responses.
All four large reviewers cleared 7992e6e37a..43f0e1109a in round two.

### Phase 2: Stage-surface recovery pill (Variant A)

Implement the approved Variant A pill (6552) as node-level DOM in the stage
surface (`.ws-companion`, `dashboard-companion.css`), wired to the Phase 1
`resetAndRetry()`:

- Visibility: render only when auto-recovery has stopped and the attachment is
  locked in `static` fallback; hidden during normal operation and silent
  auto-recovery; hidden while the character is hidden (`.ws-companion-restore-btn`
  remains the only affordance, 6553); reappear immediately on restore if still
  locked.
- Placement/geometry literally per (6552): 26 px frosted pill, docked in the
  rail slot bottom-left with the `>= 58px` left clamp clearing
  `.ws-companion-dock` gear/remote buttons, shortened label at `<= 230px`
  rail width, bottom-center in floating mode; busy state pulses the dot and
  shows the retrying label until the state machine settles, then the pill
  leaves (`.leaving` transition).
- Interaction: click calls current-tab `resetAndRetry()` directly on
  `WsCompanion.stateMachine` — no BroadcastChannel broadcast. Exclude the pill
  from pointer events under `:root[data-shell][data-fdim]` (join the
  `dashboard-companion.css:37-46` list).
- Settings alignment: `dashboard-settings-companion-packs.js` Retry
  (:502-506) performs the same full `resetAndRetry` reset (6547) via the
  existing `retry` channel message, so it revives budget-exhausted and
  permanently-latched packs.
- i18n: new pill/narrow/retrying/tooltip keys in all 11 `wsi18n` locale tables
  (literal Korean examples in (6552) are the `ko` values; every other locale
  gets its translation in the same change, swept by `keys_test.go`); Go rebuild
  after TS/key changes (live-ui-workflow Trap 4).
- CSS tokens per `dashboard-style.md` (`--wb-card`, `--wb-warn`, `--wb-wash`,
  `--wb-shadow-hi`, `--wb-primary` focus ring); no new raw colors.

Verification: targeted browser tests (`-tags browser -run` scoped to the
companion stage/state-machine tests only) for pill visibility matrix
(normal / auto-recovering / transient-exhausted / deterministic latch /
hidden-character / fdim), docked 220, 230, 231, and 240 px widths with hover controls
and unread bubble, floating mode, and click -> `resetAndRetry` -> settled
recovery; plus a side-by-side visual capture comparison against
`ai-docs/assets/mockups/261222/companion-recovery-pill/index.html` (6548) —
live capture at 220, 230, 231, and 240 px docked (hover controls + unread bubble shown)
and floating mode beside the mockup's Variant A scenes.

### Result (58eb92d24d) - 2026-12-22

Added the localized Variant A recovery pill to the stage. It follows the
full rail width independently of the trimmed VRM canvas, uses the short label
at 230 px and below, and tracks the floating body in roam mode. Stage Retry
resets only this tab. Settings keeps the existing channel and calls the same
reset through its receiver. All eleven locale tables include the six keys.

Verified the Go rebuild, wsi18n suite, six shell, CSS, embed and Settings tests,
package assets, frontend verify (4,949 TypeScript and 2,538 Node passes, three
opt-in skips), 96 focused dashboard tests, static guards and stage, default
authority and recovery browsers. TestMain permits the optional screenshot
directory. The recovery matrix passed with and without captures, including
keyboard, tab isolation, hidden/restore, modal dimming and both lock types.

Compared /private/tmp/ws-companion-261222-visual/contact-sheet-live-vs-mockup.png
with the approved Variant A at 92bff0692a. Pill geometry, tokens and labels
matched in docked 220/230/231/240 px and floating scenes. The required 58 px
left clamp plus 178 px width extends 5 px past a 231 px rail. The live stage
keeps the edge visible. Three extra out-of-suite relay and VRM overlay tests
also failed on base 2c3f8e4533 with identical assertions, tracked as #293.
Both lite reviews cleared b0759be5ef..58eb92d24d and requested full review
of transition timer ownership and cleanup in the integrated candidate.

### Phase 3: Frontend dump diagnostics enrichment

Enrich `companionOf()` in
`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect.js`
per (6550), keeping schema `werkschaft.frontend-dump.v1` and the companion
snapshot strictly `< 10 KB`, strictly whitelisted:

- `stage` snapshot from the mounted stage (RAF frame/idle-timer activity,
  last VRM render age, lease activity, mixer presence) exactly as sketched in
  (6550).
- `rig` whitelisted subset of `rig.debugState()`
  (`dashboard-companion-vrm.js:847-896` fields listed in (6550)) plus the
  clip-v2 `layered-mixer` serializable lane summary (`LayeredMixerState`,
  `layered-mixer.ts:48-58`; no live `player-slot` objects).
- `conductor` read-only accessor added to `host.ts` / `update-host.ts` and
  re-exported through `companion-state-machine.ts` into the served
  `companion-state-machine.mjs` bundle, sketched in (6550) (generation,
  strikes, paused, inflight, pending updates/ack, last-ack age, current
  adaptive startup budget).
- `history` 16-entry ring in `dashboard-companion-state-machine.js` recording
  `{ atMs, kind, target, reason, recoverable, recoveryCount, action }` across
  faults, fallbacks, timer arm/fire/cancel, visibility retry, and manual
  reset-and-retry (6550 sketch).
- Selector fix: replace `#companion-stage` in `KEY_SELECTORS` (:25) with
  `.ws-companion` and `#rail-companion-slot`.
- Redaction/size guarantees: zero PII / `sessionId` / raw `scriptText` / hex
  `etag` / live objects / `run.recent`; total companion snapshot `< 10 KB`.
- TS/asset regen for the `.mjs` bundle; dump unit/contract/route tests
  (existing `frontend-dump.test.cjs` / `frontend-dump.browser.cjs` /
  `frontend_recovery_browser_test.go` surfaces, targeted filters only).
- Append the concrete source-backed T0 scenario row for this additive dump
  change to `ai-docs/manuals/release-compatibility.md` (6551).

Verification: dump unit tests assert each sketch's field set and whitelist
absence (no `scriptText`, `etag` hex, `sessionId`, `run.recent`), a size test
asserts the serialized companion snapshot stays `< 10 KB`, browser/route tests
confirm the `.ws-companion` / `#rail-companion-slot` selectors resolve and the
schema string remains `werkschaft.frontend-dump.v1`.

### Result (6a1eab3982) - 2026-12-22

Kept werkschaft.frontend-dump.v1 and added stage, rig, conductor and history
to the companion snapshot. The stage counts mixer applications locally. The
host reports legacy call activity and update queue state. lastAckAgeMs uses
the ticker's acknowledgement request marker. A detached 16-entry history
survives manual retry on the same attachment. The collector uses closed codes,
redacts authored values even in legacy fields, maps ws-companion-clip/v2 to
clip-v2, and bounds the embedded JSON below 10,000 bytes. It resolves
.ws-companion and #rail-companion-slot. Compatibility row 69 documents T0
in both directions with unchanged Go ZIP transport and Settings retry wire.

Rebuilt 95 bundles and checked package assets and the served accessor. Go
build, wsi18n, static guards, 16 focused Go checks, 224 state-machine tests,
132 focused Node tests and frontend verify passed (4,953 TypeScript and
2,543 Node passes, three opt-in skips). Eight browser-tagged checks passed.
The real mounted-stage snapshots were 1,576 to 3,967 bytes across healthy,
transient lock, permanent fault and both manual retries. Both selectors
resolved. The locked snapshot held 16 entries. The build flagged the existing
remote-chat size. Browser fixtures reported an asserted stall warning, four
non-sandbox HTTP responses and two session iframe ResizeObserver notices.

The integrated full review of 2c3f8e4533..6a1eab3982 cleared correctness, fit,
test and performance at the large tier. All four reviewed both Phase 2
lifecycle concerns. One minor coverage gap remains. Tests verify ordinary
pill dismissal but do not interrupt the exit transition with suspension
or disposal. Reviewers confirmed both paths clear the timer and listener.
