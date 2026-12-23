---
title: 컴패니언 복구 정책 완화 · 자동 재기동 · 진단 덤프 호스트 세부 사유 코드 추가
blocked-by:
  - 261222-feat-companion-fsm-recovery-ui-and-dump
related:
  261222-feat-companion-fsm-recovery-ui-and-dump: follow-up relaxing recovery thresholds, cycle charging, wake-up, and host sub-reasons
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 427fcd3c7b143103
sage-review-design-reviewed: 427fcd3c7b143103
completed: 2026-12-23
---

# Companion Recovery Policy Relaxation, Auto-Wake, and Host Fallback Sub-Reason Codes

## Background

During live Windows dogfooding of `261222-feat-companion-fsm-recovery-ui-and-dump`, the Owner observed the companion recovery pill (`상태 머신 멈춤` / `멈춤`) appearing noticeably frequently and asked whether the default recovery policy is too strict. Incident causality under Windows/AhnLab load remains an Owner-reported hypothesis without a supplied live artifact; code verifies thresholds and paths, not that causal attribution. Code inspection of the companion host (`agents-plugin-tool/frontend/src/lib/companion-state-machine/{types,host,update-host}.ts`), state machine (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-state-machine.js`), and diagnostic dump collector (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect.js`) identified four candidate contributing mechanisms:

1. **Hair-trigger host limits and permanent 200ms init timeout:** `INIT_TIMEOUT_MS` (`200ms`, `booted -> ready`) is classified as `recoverable: false` (permanent manual-only, zero auto-retries), so any transient CPU/AV spike during worker startup immediately latches the permanent pill. Runtime tripwires (`SELF_BUDGET_MS=5`, `CALL_TIMEOUT_MS=50`, `STRIKE_LIMIT=3` (three consecutive strikes; no universal ~150ms minimum, since self-budget and handler exceptions also strike: `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts#L674-L747`), `HARD_STALL_MS=250`) also fire easily under normal Windows desktop / AhnLab V3 load.
2. **Double-charging the 10-minute rolling window and dropping a healthy default conductor:** On a transient primary-pack fault, `fallbackSandbox` / `replaceWithDefault` charges `recoveryTimes` once to spawn the default conductor, and the scheduled recovery timer charges `recoveryTimes` a second time when it fires (`2` charges per fault cycle against `RECOVERY_WINDOW_MAX=6`). Once exhausted (~3 brief cycles in 10 minutes), `fallbackSandbox` / `replaceWithDefault` skips spawning the healthy default conductor altogether and drops straight to `staticFallback(att, run, "automatic recovery window exhausted", true, "recovery-window-exhausted")` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-state-machine.js#L1275-L1280`), locking the pill even though the default conductor never failed.
3. **No automatic wake-up timer on lock:** Once locked in transient static fallback (either from `recoveryTimes.length >= RECOVERY_WINDOW_MAX` or `recoveryCount >= RECOVERY_DELAYS_MS.length` over ~80s in default mode), no timer re-arms when the 10-minute window expires or after a quiet cooldown. A continuously visible dashboard stays latched on the pill indefinitely until a hidden->visible tab cycle (`maybeVisibilityRetry`) or manual Retry click.
4. **Coarse host-fallback diagnostic history:** `recordHistory` records `host-fallback` without distinguishing which host tripwire fired (init timeout, hard stall, strike limit cause, startup timeout, or protocol error), because messages are redacted in dumps (`(6558)`).

## Decisions

- **(6750)=a (Owner 2026-12-23; remapped from board `(6675)` to avoid collision with `6674-6749` on `origin/develop`):** Proceed directly with 4-axis companion recovery policy relaxation and closed diagnostic dump host sub-reason codes, without expanding the Settings UI with user-configurable recovery sensitivity controls.
  - **Rejected:** Option b (defer relaxation until a live diagnostic dump is captured); Option c (add a recovery sensitivity selector to the Settings UI).
- **(6751)=a (Owner 2026-12-23; supersedes permanent init-timeout classification in predecessor (6546), `261222-feat-companion-fsm-recovery-ui-and-dump`):** Relax companion host timeout/strike constants and reclassify `INIT_TIMEOUT_MS` as transient (`recoverable: true`):
  - `INIT_TIMEOUT_MS`: `200` (permanent) -> `1500` (transient, `recoverable: true`)
  - `HARD_STALL_MS`: `250` -> `1000` (aligns with `UPDATE_ACK_MS = 1000`)
  - `SELF_BUDGET_MS`: `5` -> `15`
  - `CALL_TIMEOUT_MS`: `50` -> `150` (`850ms` below `HARD_STALL_MS`, maintaining >=100ms margin for `responsiveDeadline` 100ms slices and `stallTolerantDeadline` >10ms jitter re-arm)
  - `STRIKE_LIMIT`: `3` -> `5`
  - Genuine deterministic errors (script syntax error / script evaluation or load failure after bytes arrive, `bridge-hello-failed`, `worker-ready-failed`, `protocol-no-duration`, `protocol-error`, `invalid-intent`, `invalid-mixer-state`, `script-oversize`, and default conductor-requested `{fallback: true}`) remain permanent manual-only (`recoverable: false`).
  - **Rejected:** Option b (`INIT_TIMEOUT_MS=1000`, `HARD_STALL_MS=500`, `SELF_BUDGET_MS=10`, `CALL_TIMEOUT_MS=150`, `STRIKE_LIMIT=4`).
- **(6752) (initial =a, reopened =b) (Owner 2026-12-23; supersedes rolling cap of `6` in `261222-feat-companion-fsm-recovery-ui-and-dump` while preserving (6556) `30s` healthy-reset retention of `recoveryTimes`):**
  - Raise `RECOVERY_WINDOW_MAX` from `6` to `12` per `600000ms` (10-minute rolling window); keep `HEALTHY_RESET_MS = 30000` resetting `recoveryCount = 0` only without erasing `recoveryTimes`, per predecessor (6556).
  - **Single-charge cycle accounting:** Charge `recoveryTimes` (`recordAutoAttempt`) once per actual recovery restart attempt (scheduled recovery timer fire, visibility retry, or auto-wake fire) — never on primary->default safety fallback handoffs (`fallbackSandbox` / `replaceWithDefault`).
  - **Healthy-default protection:** Always allow safety fallback to the healthy default conductor (`fallbackSandbox` / `replaceWithDefault`) even when a primary user pack exhausts its retry budget (`recoveryCount >= RECOVERY_DELAYS_MS.length` or `recoveryTimes.length >= RECOVERY_WINDOW_MAX`), keeping the animated default avatar running while the primary pack stays latched (`packLatched`) rather than skipping default spawn and dropping to static fallback + locked pill.
  - **Automatic lock wake-up:** When transient lock is reached (either static-locked after default failure exhaustion or `packLatched` while running healthy default), schedule an automatic wake-up timer for `max(windowReadyAt, cooldownReadyAt) - now` (clamped `>= 1000ms`), where `windowReadyAt = oldestChargeAt + 600000` only at rolling-cap exhaustion (otherwise `0`) and `cooldownReadyAt = lastAutoAttemptAt + 120000` only at backoff exhaustion (otherwise `0`); if both apply, wait for the later term. `LOCK_WAKE_COOLDOWN_MS = 120000`. On wake fire, clear the wake slot, reset `recoveryCount = 0`, clear transient latches, charge one attempt via `recordAutoAttempt`, and restart recovery; suspend/resume cleanly on document visibility pause.
  - **Round 1 rejected:** Option b (keeping `RECOVERY_WINDOW_MAX = 6`); round 1 confirmed option a (raise to 12).
  - **Owner correction 2026-12-23:** Round 2 confirmed option b (conditional wake terms). Round 2 rejected option a (unconditional formula): `max(oldestChargeAt + 600000, lastAutoAttemptAt + 120000)`, which adds roughly 10-minute waits after short four-attempt bursts despite remaining rolling-window capacity.
- **(6753) (initial =ok, reopened =a) (Owner 2026-12-23):** Use a dedicated `autoWakeTimer` / `wakePending` slot (reusing existing visibility suspend/resume pause bookkeeping) separate from `recoveryTimer` (`hasPendingRecovery`).
  - **Rejected:** Reusing `recoveryTimer`, which would make `recoveryStateFor` return `""` (hiding the manual Retry pill during multi-minute lock waits) and make `maybeVisibilityRetry` early-return instead of allowing immediate tab-return retry after the 15s visibility cooldown. Cancel pending `autoWakeTimer` on `resetAndRetry`, `scriptChanged`, `engineChanged`, or `stop`. For `maybeVisibilityRetry`, cancel only after eligibility checks pass and the retry actually proceeds; preserve/re-arm wake on refusal (full rolling window or active cooldown). Resume wake independently of `resumedRecovery` so it cannot suppress an eligible visibility retry.
  - **Owner correction 2026-12-23 (reopened (6753), option a):** Confirmed accepted-retry-only cancellation above. Rejected option b (always cancel then re-arm on refusal).
- **(6754) (initial =ok, reopened =a) (Owner 2026-12-23):** Pass an explicit closed-code `hostReason` parameter through `fallBack(...)`, `strike(...)`, and `update-host` deps into `recordHistory` and `dashboard-frontend-dump-collect.js`, and expose bounded attachment budget telemetry (`recoveryWindowUsed`, `recoveryWindowMax`, `autoWakePending`).
  - Literal closed `hostReason` code set (14 values):
    - `bridge-timeout` (startup timeout before `initPosted`, transient)
    - `worker-start-timeout` (startup timeout after `initPosted`, transient)
    - `init-timeout` (`booted -> ready` > `INIT_TIMEOUT_MS`, transient)
    - `hard-stall` (legacy or update ack / `stepUpdate` > `HARD_STALL_MS`, transient)
    - `call-timeout` (legacy `CALL_TIMEOUT_MS` strike / strike-limit, transient)
    - `self-budget` (worker self-time > `SELF_BUDGET_MS` strike / strike-limit, transient)
    - `handler-throw` (handler exception strike / strike-limit, transient)
    - `protocol-no-duration` (reply missing duration, permanent)
    - `protocol-error` (protocol / clone error, permanent)
    - `invalid-intent` (invalid legacy intent, permanent)
    - `invalid-mixer-state` (invalid update mixer state, permanent)
    - `script-oversize` (script > `SCRIPT_MAX_BYTES`, permanent)
    - `bridge-hello-failed` (bridge hello `ok: false`, permanent)
    - `worker-ready-failed` (worker ready `ok: false`, permanent)
  - **Rejected:** Parsing free-text warning strings for sub-reasons (violates `(6558)` closed-code redaction invariant).
  - **Compatibility Tier (`ai-docs/manuals/release-compatibility.md`):** **`T1`** (display-degraded) under existing `werkschaft.frontend-dump.v1` schema with the companion-snapshot section within the existing `<10000B` budget; the whole-dump limit remains 48 MiB.
    - **Owner correction 2026-12-23:** Confirmed companion-snapshot budget scope (reopened (6754), option a). Rejected introducing whole-dump size reduction scope; preserve unrelated diagnostic sections and the existing 48 MiB whole-dump limit.
    - Old collector reading new state machine (`dashboard-frontend-dump-collect.js` `cleanHistory` / `cleanAttachment` allowlists): drops unknown fields cleanly -> `T0`.
    - New collector reading old state machine / older dump: missing `hostReason`, `recoveryWindowUsed`, `recoveryWindowMax`, `autoWakePending` default cleanly (`null`/`0`/`false`/omitted), and any unknown string degrades to `[redacted]` -> `T1` display-degraded (no data overwrite, no refusal).
- **(6755)=ok (Owner 2026-12-23):** Author as standalone single-phase `feat` ticket `261223-feat-companion-recovery-policy-relaxation-and-subreasons`, keeping `.done/` ticket `261222-feat-companion-fsm-recovery-ui-and-dump` immutable and excluding Settings UI sensitivity controls.
- **(6756)=ok (Owner 2026-12-23):** Verify under `frontend-fast-verify-policy-20261213` and `rule.unified-test-wait-criteria`: update pinned TS/classic/dump/browser assertions and verify via fast quantitative gates plus targeted `-tags browser -run` companion recovery tests (no unfiltered browser suite).

- **(6757) (announced; auto-confirmed from fact-populator decision gap):** Healthy-default protection covers both `fallbackSandbox` and `replaceWithDefault`, regardless of `run.defaultMode`. Decision (6752) explicitly names both safety handoffs; `replaceWithDefault` sets `run.defaultMode = true` (`dashboard-companion-state-machine.js:1257-1283`), so testing only `defaultMode === false` excludes a required representation. Preserve primary transient latching and the healthy default in both paths.
- **(6758) (technical; auto-confirmed from fact-populator decision gap):** Store optional closed `hostReason` on each host-origin history entry returned inside `recoverySnapshot.history`, omitting it for non-host entries and older snapshots. Keep the three budget fields on the attachment snapshot. Per-entry attribution over a separate snapshot-level last-reason field avoids a stale reason surviving unrelated events and keeps one bounded source of diagnostic truth. Unknown collector inputs still redact to `[redacted]`; test host/non-host/old snapshots.
  - **Rejected:** A separate snapshot-level last-host-reason field, which duplicates history and needs an otherwise unspecified reset lifecycle.

- **(6759) (technical; auto-confirmed from autonomous design issue):** Carry optional closed `hostReason` in the `SandboxState` fallback result as well as diagnostic events, and thread it through both startup `load()` failure-history paths (`dashboard-companion-state-machine.js:1185-1190,1233-1241`). Prefer this structured fallback-result transport over relying only on diagnostics, because startup diagnostics are ignored before readiness. Verify startup init/bridge/worker failures reach bounded dump history without raw text.
  - **Rejected:** Diagnostic-events-only transport, which loses pre-ready sub-reasons.
- **(6760) (technical; auto-confirmed from autonomous design issue):** Give wake callbacks the existing generation and pending-record ownership guards; clear stale wake on restart and prevent wake charging/restarting while ordinary recovery is pending. Verify a healthy default resets backoff while a primary wake is pending, then the default faults and ordinary recovery begins. Shared restart exclusion over independent competing timers prevents double charging and stale resurrection.
  - **Rejected:** Independent unguarded wake/backoff timers.

## Constraints

- **Landing prerequisite:** `261222-feat-companion-fsm-recovery-ui-and-dump` is already `.done/`; the explicit `blocked-by` edge protects the existing host/recovery/dump foundation at dispatch.
- **Approved visual reference:** Preserve Variant A from `ai-docs/assets/mockups/261222/companion-recovery-pill/index.html` (prior ticket (6548), (6552)). Verify a live result capture side by side against this reference at docked 220/230/231/240 px (hover controls + unread bubble) and floating mode; retain locked/manual-Retry visibility while auto-wake is pending, plus hidden-stage suppression.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Legacy loop timeout margin:** In `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts`, `CALL_TIMEOUT_MS` (`150ms`) must remain at least `100ms` below `HARD_STALL_MS` (`1000ms`) as the confirmed design margin for `responsiveDeadline` (`100ms` slices) and `stallTolerantDeadline` (`>10ms` jitter re-arm). Independent jitter-sensitive deadlines do not prove universal ordering; verify representative deterministic clock schedules without claiming an OS-wide guarantee.
- **Closed-code dump redaction (`(6558)`):** Sub-reason codes must flow as explicit closed-code arguments from host call sites (`fallBack`, `strike`, and `update-host` deps) into state-machine history and the dump collector allowlist; never parse free-text error strings or emit raw messages in dumps.
- **Dump size & compatibility (`ai-docs/manuals/release-compatibility.md`):** Keep the companion snapshot within `werkschaft.frontend-dump.v1` under the existing `<10000B` budget (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect.js#L301-L305`); the whole dump has a separate 48 MiB limit (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-core.js#L12`). Cross-version compatibility is `T1` (`old->new` = `T0`, `new->old` = `T1` display-degraded); update `ai-docs/manuals/release-compatibility.md` scenario table if the companion dump surface row requires recording the `T1` additive fields.
- **Pause/visibility safety:** The `autoWakeTimer` must freeze remaining time whenever the document is hidden/paused (matching `recoveryTimer` suspend/resume semantics) so hidden tabs never spin recovery attempts in the background, and must never suppress `recoveryStateFor` pill display (`"locked"`) or block `maybeVisibilityRetry` (`VISIBILITY_COOLDOWN_MS = 15000`).
- **Non-goals:** Do not modify `.done/` ticket `261222-feat-companion-fsm-recovery-ui-and-dump`; do not add user-facing recovery sensitivity controls to the Settings UI (`(6750)=a`); do not alter the Variant A pill visual geometry, tooltips, or hidden-stage suppression contract (`(6552)`, `(6553)`).
- **Manuals & test rules:** Comply with `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria` — no new fixed sleeps or per-test timeout literals), `ai-docs/manuals/release-compatibility.md`, and `frontend-fast-verify-policy-20261213`.

## Prior Decisions

- 261222-feat-companion-fsm-recovery-ui-and-dump (2026-12-22, Decisions): "The 30 s healthy reset clears the transient/backoff counter, not timestamps of automatic generations still inside the 10-minute window." — bearing: constrains
- cd24621e304 (2026-12-22, commit): "scheduleRecovery increments recoveryCount from 1 through RECOVERY_DELAYS_MS.length (4 entries)" — bearing: constrains
- bc8a725a3eb (2026-12-22, commit): "History is an attachment-local 16-entry ring stored on the attachment (not the run)" — bearing: constrains
- e34f867b0e4 (2026-12-13, commit): "applyMixer ignores emits while authority is 'static'." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names frontend types/host/update-host, dashboard state machine, dump collector and existing tests. |
| scope.surface | cross-module | SandboxDiagnostic, update-host deps, WsCompanion.stateMachine snapshots and dump allowlists. |
| scope.new_public_symbol | yes | Phase 1 introduces exported HostFallbackReason in types.ts. |
| scope.new_type_contract | yes | Optional hostReason diagnostic field, dependency signatures and additive attachment telemetry. |
| scope.test_surface | existing | host.test.ts, update-host.test.ts, internal/wsdashboard/frontend-companion-default-conductor.test.js, testdata/frontend-dump.test.cjs and companion-recovery.browser.cjs under agents-plugin-tool/. |
| complexity.reuse_points | confirmed | Existing recordAutoAttempt, scheduleRecovery, recoveryStateFor, visibility pause bookkeeping, recordHistory and collector allowlists. |
| complexity.side_effect_risk | high | Wake callbacks and visibility/manual resets compete for primary/default generation ownership. |
| risk.correctness | high | Single-charge accounting, permanent latches and independent rolling-window/backoff clocks must agree. |
| risk.fit | moderate | Conditional wake timing and companion-only dump budget are Owner-confirmed; preserve existing pill geometry and hidden-stage behavior. |
| risk.test | high | Fake clocks must exercise window expiry, backoff exhaustion, visibility pause and stale callbacks across host types. |
| risk.security_or_contract | high | Host reason codes cross diagnostic boundaries and must retain closed-code redaction, bounded snapshot size and old-snapshot handling. |

## Phases

### Phase 1: Relax Host & State-Machine Recovery Policy, Add Auto-Wake, and Record Closed Host Sub-Reason Codes

Implement all four settled axes across the companion sandbox host, dashboard state machine, diagnostic dump collector, and test suites:

1. **Companion host constants & explicit closed sub-reason codes (`agents-plugin-tool/frontend/src/lib/companion-state-machine/{types,host,update-host}.ts`):**
   - Update constants in `types.ts`:
     - `INIT_TIMEOUT_MS = 1500` (was `200`)
     - `HARD_STALL_MS = 1000` (was `250`)
     - `SELF_BUDGET_MS = 15` (was `5`)
     - `CALL_TIMEOUT_MS = 150` (was `50`)
     - `STRIKE_LIMIT = 5` (was `3`)
   - Update `onBooted` init timeout in `host.ts` to call `fallBack(..., true, "init-timeout")` (reclassified from `recoverable: false` to `recoverable: true`; update the `host.ts` classification header comment accordingly).
   - Add a typed closed `HostFallbackReason` union (the 14 literal codes in `(6754)`) in `types.ts`, attach `hostReason?: HostFallbackReason` to host diagnostic events (`strike` and `fallback`), thread the explicit code through `fallBack(...)`, `strike(...)`, and `update-host.ts` deps interface, split startup timeout by `initPosted` (`bridge-timeout` vs `worker-start-timeout`), extend the `SandboxState` fallback result with optional closed `hostReason` and thread it through both startup `load()` failure-history paths per (6759) (pre-ready diagnostics alone are insufficient), and pass the triggering strike code (`call-timeout` / `self-budget` / `handler-throw`) through `strike()` into strike-limit fallback without parsing free text.

2. **State-machine single-charge accounting, healthy-default protection, and dedicated auto-wake timer (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-state-machine.js`):**
   - Raise `RECOVERY_WINDOW_MAX = 12` (was `6`); add `LOCK_WAKE_COOLDOWN_MS = 120000`; retain `RECOVERY_DELAYS_MS = [1000, 4000, 15000, 60000]`, `RECOVERY_WINDOW_MS = 600000`, `VISIBILITY_COOLDOWN_MS = 15000`, `HEALTHY_RESET_MS = 30000` (still resetting `recoveryCount = 0` only without erasing `recoveryTimes`).
   - Remove window charging from safety handoff spawns (`fallbackSandbox` and `replaceWithDefault`): never call `recordAutoAttempt` or abort into `staticFallback(true, "recovery-window-exhausted")` when switching a failing primary user pack to the healthy default conductor. Charge `recoveryTimes` strictly once per actual recovery restart attempt (scheduled recovery timer fire, `maybeVisibilityRetry`, or `autoWakeTimer` fire).
   - When a primary user pack exhausts retries (`recoveryCount >= RECOVERY_DELAYS_MS.length` or `!autoAttemptAllowed`) while the default conductor is healthy (both `fallbackSandbox` and `replaceWithDefault` representations, regardless of `defaultMode`, per (6757)), keep the healthy default conductor running (`defaultFailed === false`, pill hidden), latch the primary pack (`packLatched`), and arm the dedicated `autoWakeTimer` to re-attempt the primary pack once eligible.
   - Add a dedicated `autoWakeTimer` / `wakePending` slot (and remaining-ms pause field) separate from `recoveryTimer` / `hasPendingRecovery`:
     - Armed whenever a transient lock prevents `scheduleRecovery` from scheduling an immediate backoff retry (both static-locked transient default failures and `packLatched` transient primary failures). Never armed for permanent failures (`defaultPermanentFailure` or permanent primary latch).
     - Delay calculation: compute `windowReadyAt = (recoveryTimes.length >= RECOVERY_WINDOW_MAX) ? (recoveryTimes[0] + RECOVERY_WINDOW_MS) : 0`, `cooldownReadyAt = (recoveryCount >= RECOVERY_DELAYS_MS.length && lastAutoAttemptAt > 0) ? (lastAutoAttemptAt + LOCK_WAKE_COOLDOWN_MS) : 0`, `delay = Math.max(1000, Math.max(windowReadyAt, cooldownReadyAt) - now)`.
     - Keep `recoveryStateFor` returning `"locked"` while `wakePending` is true in static fallback (pill stays visible so the user can still click manual Retry immediately).
     - Keep `maybeVisibilityRetry` unblocked when only `wakePending` is true; cancel `autoWakeTimer` on `resetAndRetry`, `scriptChanged`, `engineChanged`, or `stop`. For `maybeVisibilityRetry`, cancel only after eligibility checks pass and retry actually proceeds; preserve/re-arm on refusal for full window or visibility cooldown. Resume wake independently of `resumedRecovery` so it cannot suppress eligible visibility retry, per corrected (6753).
     - Apply generation and pending-record guards to wake callbacks, clear stale wake on restart, and prevent wake from charging/restarting while ordinary recovery is pending, per (6760).
     - Freeze/resume `autoWakeTimer` remaining delay cleanly in `syncVisibility` / pause hooks identically to `recoveryTimer`.
     - On `autoWakeTimer` fire: clear wake slot, prune aged `recoveryTimes`, verify non-permanent and still locked/latched, if still `!autoAttemptAllowed` re-arm for the remaining window expiry, else reset `recoveryCount = 0`, clear transient latches, charge one attempt via `recordAutoAttempt`, record history action (`auto-wake`), and restart recovery.

3. **Diagnostic dump closed `hostReason` and attachment budget telemetry (`dashboard-companion-state-machine.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect.js`):**
   - Extend `recordHistory` entries returned in `recoverySnapshot.history` with optional closed `hostReason` (from the 14-code set; omitted when non-host or absent in older snapshots; no separate snapshot-level field, per (6758)) and include `auto-wake` in the closed history `action` set.
   - Extend `recoverySnapshot` / attachment snapshot with `recoveryWindowUsed` (pruned length of `recoveryTimes`), `recoveryWindowMax` (`RECOVERY_WINDOW_MAX`), and `autoWakePending` (boolean).
   - Update `dashboard-frontend-dump-collect.js` closed allowlists (`cleanHistory`, `cleanAttachment`, and closed code sets) so valid `hostReason` and `auto-wake` pass through verbatim, unknown values degrade to `[redacted]`, older snapshots without the new fields default cleanly (`T1`), and the serialized companion snapshot stays `<10000B` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect.js#L301-L305`).
   - Rebuild bundled frontend assets (`node frontend/build.mjs --install` and `generate-package-assets.py` as required by the repo build pipeline).

4. **Tests & Verification (`frontend-fast-verify-policy-20261213`, `rule.unified-test-wait-criteria`):**
   - Update pinned assertions and add new coverage in:
     - `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.test.ts` (new constants, `init-timeout` now `recoverable: true` + `hostReason: "init-timeout"`, `bridge-timeout` vs `worker-start-timeout` split, strike-cause `hostReason` propagation, `CALL_TIMEOUT_MS` < `HARD_STALL_MS` margin)
     - `agents-plugin-tool/frontend/src/lib/companion-state-machine/update-host.test.ts` (new constants, closed `hostReason` codes on ack/stepUpdate stall, self-budget, handler-throw, protocol/mixer errors)
     - `agents-plugin-tool/internal/wsdashboard/frontend-companion-default-conductor.test.js` (single-charge per cycle, `WINDOW_MAX = 12` surviving 30s healthy resets, healthy-default protection when primary exhausts budget, `autoWakeTimer` firing for both backoff-exhausted lock and window-exhausted lock while keeping `recoveryStateFor === "locked"` and keeping `maybeVisibilityRetry` unblocked, pause/resume freezing wake timer, refused visibility retry preserving/re-arming wake for both full-window and cooldown refusal, accepted visibility retry canceling wake, independent wake resume not suppressing visibility retry, stale wake callbacks, healthy-default reset followed by default fault while primary wake is pending, startup `load()` fallback-code transport, `hostReason` + attachment budget fields in snapshot)
     - `agents-plugin-tool/internal/wsdashboard/testdata/frontend-dump.test.cjs` (closed `hostReason` allowlist + unknown redaction + `recoveryWindowUsed`/`recoveryWindowMax`/`autoWakePending` + backwards-compatible old-snapshot defaults + `<10000B` budget)
     - `agents-plugin-tool/internal/wsdashboard/testdata/companion-recovery.browser.cjs` (updated closed sets and locked-state pill visibility with `autoWakePending`)
   - Run verification gates:
     - `node frontend/build.mjs --install`
     - `npm run --prefix frontend verify`
     - `python scripts/generate-package-assets.py` (if applicable per repo asset pipeline)
     - `go test ./internal/frontendcontract/...`
     - Targeted untagged Go tests (`go test -run 'TestFrontendCompanionAuthorityContracts|TestFrontendDumpClientContracts' ./internal/wsdashboard`, from `agents-plugin-tool/`; entrypoints: `agents-plugin-tool/internal/wsdashboard/frontend_node_suites_test.go#L89-L94` and `agents-plugin-tool/internal/wsdashboard/frontend_dump_client_test.go#L7-L12`)
     - Targeted browser tests (`go test -tags browser -run 'TestCompanionRecovery|TestFrontendDump' ./internal/wsdashboard`) — no unfiltered `-tags browser` suite.

   - If any UI/stage file is touched, run the approved Variant A visual/no-regression side-by-side capture check specified in Constraints (docked 220/230/231/240 px and floating mode).

### Result (d5c8839e99) - 2026-12-23

The host now allows 1500 ms for initialization, 1000 ms for hard stalls, 150 ms for calls and 15 ms for self-time, with five consecutive strikes. Initialization timeout is transient. Both startup results and runtime diagnostics carry closed host codes.

Safety handoffs to the default conductor are free. Each automatic restart spends one of 12 attempts per ten minutes. A 30-second healthy period resets backoff while retaining charges. A dedicated wake timer waits for the applicable window or cooldown, freezes while paused, and keeps manual Retry available during a static lock. A permanent primary failure cancels the wake even during a reversible handoff. Settings and pill styling stayed unchanged.

The v1 collector preserves the 14 allowed host codes, auto-wake history and attachment budget telemetry. Scenario 69a records T1 compatibility, including old collectors redacting the new action. The companion section stays below 10,000 bytes and the whole dump keeps its 48 MiB cap.

- The frontend build produced 99 bundles including the worker bridge. Package generation and `--check` passed. `npm run --prefix frontend verify` passed with 7,651 tests passing and six unrelated browser cases skipped.
- `go test ./internal/frontendcontract/...`, six untagged dashboard checks and 16 targeted `-tags browser` checks passed. Both frontend contract entrypoints require the browser tag. The run included 64 conductor and 35 dump cases. No warnings.
- Compared `/private/tmp/companion-recovery-pupil-pond-paver/variant-a.png` with `ai-docs/assets/mockups/261222/companion-recovery-pill/index.html`. The recovery pill matched at docked 220, 230, 231 and 240 px and in floating mode. The browser test confirmed hidden-stage suppression and enabled Retry while a wake was pending.
- Full independent correctness, fit, test and performance reviews cleared `2e42bd8351..d5c8839e99`. Fit noted two optional cleanups in the visibility predicates and defensive timer clearing. All existing restart paths already cancel wake through `stop`.
