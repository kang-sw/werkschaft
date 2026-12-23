---
title: 컴패니언 복구 정책 완화 · 자동 재기동 · 진단 덤프 호스트 세부 사유 코드 추가
related:
  261222-feat-companion-fsm-recovery-ui-and-dump: follow-up relaxing recovery thresholds, cycle charging, wake-up, and host sub-reasons
---

# Companion Recovery Policy Relaxation, Auto-Wake, and Host Fallback Sub-Reason Codes

## Background

During live Windows dogfooding of `261222-feat-companion-fsm-recovery-ui-and-dump`, the Owner observed the companion recovery pill (`상태 머신 멈춤` / `멈춤`) appearing noticeably frequently and asked whether the default recovery policy is too strict. Code inspection of the companion host (`agents-plugin-tool/frontend/src/lib/companion-state-machine/{types,host,update-host}.ts`), state machine (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-state-machine.js`), and diagnostic dump collector (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect.js`) identified four root causes:

1. **Hair-trigger host limits and permanent 200ms init timeout:** `INIT_TIMEOUT_MS` (`200ms`, `booted -> ready`) is classified as `recoverable: false` (permanent manual-only, zero auto-retries), so any transient CPU/AV spike during worker startup immediately latches the permanent pill. Runtime tripwires (`SELF_BUDGET_MS=5`, `CALL_TIMEOUT_MS=50`, `STRIKE_LIMIT=3` -> ~150ms minimum trip, `HARD_STALL_MS=250`) also fire easily under normal Windows desktop / AhnLab V3 load.
2. **Double-charging the 10-minute rolling window and dropping a healthy default conductor:** On a transient primary-pack fault, `fallbackSandbox` / `replaceWithDefault` charges `recoveryTimes` once to spawn the default conductor, and the scheduled recovery timer charges `recoveryTimes` a second time when it fires (`2` charges per fault cycle against `RECOVERY_WINDOW_MAX=6`). Once exhausted (~3 brief cycles in 10 minutes), `fallbackSandbox` / `replaceWithDefault` skips spawning the healthy default conductor altogether and drops straight to `staticFallback(true, "recovery-window-exhausted")`, locking the pill even though the default conductor never failed.
3. **No automatic wake-up timer on lock:** Once locked in transient static fallback (either from `recoveryTimes.length >= RECOVERY_WINDOW_MAX` or `recoveryCount >= RECOVERY_DELAYS_MS.length` over ~80s in default mode), no timer re-arms when the 10-minute window expires or after a quiet cooldown. A continuously visible dashboard stays latched on the pill indefinitely until a hidden->visible tab cycle (`maybeVisibilityRetry`) or manual Retry click.
4. **Coarse host-fallback diagnostic history:** `recordHistory` records `host-fallback` without distinguishing which host tripwire fired (init timeout, hard stall, strike limit cause, startup timeout, or protocol error), because messages are redacted in dumps (`(6558)`).

## Decisions

- **(6750)=a (Owner 2026-12-23; remapped from board `(6675)` to avoid collision with `6674-6749` on `origin/develop`):** Proceed directly with 4-axis companion recovery policy relaxation and closed diagnostic dump host sub-reason codes, without expanding the Settings UI with user-configurable recovery sensitivity controls.
  - **Rejected:** Option b (defer relaxation until a live diagnostic dump is captured); Option c (add a recovery sensitivity selector to the Settings UI).
- **(6751)=a (Owner 2026-12-23; supersedes permanent init-timeout classification in `261222-feat-companion-fsm-recovery-ui-and-dump`):** Relax companion host timeout/strike constants and reclassify `INIT_TIMEOUT_MS` as transient (`recoverable: true`):
  - `INIT_TIMEOUT_MS`: `200` (permanent) -> `1500` (transient, `recoverable: true`)
  - `HARD_STALL_MS`: `250` -> `1000` (aligns with `UPDATE_ACK_MS = 1000`)
  - `SELF_BUDGET_MS`: `5` -> `15`
  - `CALL_TIMEOUT_MS`: `50` -> `150` (`850ms` below `HARD_STALL_MS`, maintaining >=100ms margin for `responsiveDeadline` 100ms slices and `stallTolerantDeadline` >10ms jitter re-arm)
  - `STRIKE_LIMIT`: `3` -> `5`
  - Genuine deterministic errors (`bridge-hello-failed`, `worker-ready-failed`, `protocol-no-duration`, `protocol-error`, `invalid-intent`, `invalid-mixer-state`, `script-oversize`, and default conductor-requested `{fallback: true}`) remain permanent manual-only (`recoverable: false`).
  - **Rejected:** Option b (`INIT_TIMEOUT_MS=1000`, `HARD_STALL_MS=500`, `SELF_BUDGET_MS=10`, `CALL_TIMEOUT_MS=150`, `STRIKE_LIMIT=4`).
- **(6752)=a (Owner 2026-12-23; supersedes rolling cap of `6` in `261222-feat-companion-fsm-recovery-ui-and-dump` while preserving `30s` healthy-reset retention of `recoveryTimes`):**
  - Raise `RECOVERY_WINDOW_MAX` from `6` to `12` per `600000ms` (10-minute rolling window); keep `HEALTHY_RESET_MS = 30000` resetting `recoveryCount = 0` only without erasing `recoveryTimes`.
  - **Single-charge cycle accounting:** Charge `recoveryTimes` (`recordAutoAttempt`) once per actual recovery restart attempt (scheduled recovery timer fire, visibility retry, or auto-wake fire) — never on primary->default safety fallback handoffs (`fallbackSandbox` / `replaceWithDefault`).
  - **Healthy-default protection:** Always allow safety fallback to the healthy default conductor (`fallbackSandbox` / `replaceWithDefault`) even when a primary user pack exhausts its retry budget (`recoveryCount >= RECOVERY_DELAYS_MS.length` or `recoveryTimes.length >= RECOVERY_WINDOW_MAX`), keeping the animated default avatar running while the primary pack stays latched (`packLatched`) rather than skipping default spawn and dropping to static fallback + locked pill.
  - **Automatic lock wake-up:** When transient lock is reached (either static-locked after default failure exhaustion or `packLatched` while running healthy default), schedule an automatic wake-up timer for `max(oldestChargeAt + 600000, lastAutoAttemptAt + 120000) - now` (clamped `>= 1000ms`, where `LOCK_WAKE_COOLDOWN_MS = 120000` covers backoff exhaustion when `recoveryTimes.length < RECOVERY_WINDOW_MAX`, and `oldestChargeAt + 600000` covers rolling-window exhaustion). On wake fire, clear the wake slot, reset `recoveryCount = 0`, clear transient latches, charge one attempt via `recordAutoAttempt`, and restart recovery; suspend/resume cleanly on document visibility pause.
  - **Rejected:** Option b (keeping `RECOVERY_WINDOW_MAX = 6`).
- **(6753)=ok (Owner 2026-12-23):** Use a dedicated `autoWakeTimer` / `wakePending` slot (reusing existing visibility suspend/resume pause bookkeeping) separate from `recoveryTimer` (`hasPendingRecovery`).
  - **Rejected:** Reusing `recoveryTimer`, which would make `recoveryStateFor` return `""` (hiding the manual Retry pill during multi-minute lock waits) and make `maybeVisibilityRetry` early-return instead of allowing immediate tab-return retry after the 15s visibility cooldown. Cancel any pending `autoWakeTimer` whenever `maybeVisibilityRetry`, `resetAndRetry`, `scriptChanged`, `engineChanged`, or `stop` runs.
- **(6754)=ok (Owner 2026-12-23):** Pass an explicit closed-code `hostReason` parameter through `fallBack(...)`, `strike(...)`, and `update-host` deps into `recordHistory` and `dashboard-frontend-dump-collect.js`, and expose bounded attachment budget telemetry (`recoveryWindowUsed`, `recoveryWindowMax`, `autoWakePending`).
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
  - **Compatibility Tier (`ai-docs/manuals/release-compatibility.md`):** **`T1`** (display-degraded) under existing `werkschaft.frontend-dump.v1` schema within `<10000B` budget.
    - Old collector reading new state machine (`dashboard-frontend-dump-collect.js` `cleanHistory` / `cleanAttachment` allowlists): drops unknown fields cleanly -> `T0`.
    - New collector reading old state machine / older dump: missing `hostReason`, `recoveryWindowUsed`, `recoveryWindowMax`, `autoWakePending` default cleanly (`null`/`0`/`false`/omitted), and any unknown string degrades to `[redacted]` -> `T1` display-degraded (no data overwrite, no refusal).
- **(6755)=ok (Owner 2026-12-23):** Author as standalone single-phase `feat` ticket `261223-feat-companion-recovery-policy-relaxation-and-subreasons`, keeping `.done/` ticket `261222-feat-companion-fsm-recovery-ui-and-dump` immutable and excluding Settings UI sensitivity controls.
- **(6756)=ok (Owner 2026-12-23):** Verify under `frontend-fast-verify-policy-20261213` and `rule.unified-test-wait-criteria`: update pinned TS/classic/dump/browser assertions and verify via fast quantitative gates plus targeted `-tags browser -run` companion recovery tests (no unfiltered browser suite).

## Constraints

- **Legacy loop timeout margin:** In `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts`, `CALL_TIMEOUT_MS` (`150ms`) must remain at least `100ms` below `HARD_STALL_MS` (`1000ms`) so `responsiveDeadline` (`100ms` slices) and `stallTolerantDeadline` (`>10ms` jitter re-arm) cannot preempt call-timeout detection.
- **Closed-code dump redaction (`(6558)`):** Sub-reason codes must flow as explicit closed-code arguments from host call sites (`fallBack`, `strike`, and `update-host` deps) into state-machine history and the dump collector allowlist; never parse free-text error strings or emit raw messages in dumps.
- **Dump size & compatibility (`ai-docs/manuals/release-compatibility.md`):** Keep `werkschaft.frontend-dump.v1` serialized output under the existing `<10000B` budget. Cross-version compatibility is `T1` (`old->new` = `T0`, `new->old` = `T1` display-degraded); update `ai-docs/manuals/release-compatibility.md` scenario table if the companion dump surface row requires recording the `T1` additive fields.
- **Pause/visibility safety:** The `autoWakeTimer` must freeze remaining time whenever the document is hidden/paused (matching `recoveryTimer` suspend/resume semantics) so hidden tabs never spin recovery attempts in the background, and must never suppress `recoveryStateFor` pill display (`"locked"`) or block `maybeVisibilityRetry` (`VISIBILITY_COOLDOWN_MS = 15000`).
- **Non-goals:** Do not modify `.done/` ticket `261222-feat-companion-fsm-recovery-ui-and-dump`; do not add user-facing recovery sensitivity controls to the Settings UI (`(6750)=a`); do not alter the Variant A pill visual geometry, tooltips, or hidden-stage suppression contract (`(6552)`, `(6553)`).
- **Manuals & test rules:** Comply with `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria` — no new fixed sleeps or per-test timeout literals), `ai-docs/manuals/release-compatibility.md`, and `frontend-fast-verify-policy-20261213`.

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
   - Add a typed closed `HostFallbackReason` union (the 14 literal codes in `(6754)`) in `types.ts`, attach `hostReason?: HostFallbackReason` to host diagnostic events (`strike` and `fallback`), thread the explicit code through `fallBack(...)`, `strike(...)`, and `update-host.ts` deps interface, split startup timeout by `initPosted` (`bridge-timeout` vs `worker-start-timeout`), and pass the triggering strike code (`call-timeout` / `self-budget` / `handler-throw`) through `strike()` into strike-limit fallback without parsing free text.

2. **State-machine single-charge accounting, healthy-default protection, and dedicated auto-wake timer (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-companion-state-machine.js`):**
   - Raise `RECOVERY_WINDOW_MAX = 12` (was `6`); add `LOCK_WAKE_COOLDOWN_MS = 120000`; retain `RECOVERY_DELAYS_MS = [1000, 4000, 15000, 60000]`, `RECOVERY_WINDOW_MS = 600000`, `VISIBILITY_COOLDOWN_MS = 15000`, `HEALTHY_RESET_MS = 30000` (still resetting `recoveryCount = 0` only without erasing `recoveryTimes`).
   - Remove window charging from safety handoff spawns (`fallbackSandbox` and `replaceWithDefault`): never call `recordAutoAttempt` or abort into `staticFallback(true, "recovery-window-exhausted")` when switching a failing primary user pack to the healthy default conductor. Charge `recoveryTimes` strictly once per actual recovery restart attempt (scheduled recovery timer fire, `maybeVisibilityRetry`, or `autoWakeTimer` fire).
   - When a primary user pack exhausts retries (`recoveryCount >= RECOVERY_DELAYS_MS.length` or `!autoAttemptAllowed`) while the default conductor is healthy (`defaultMode === false`), keep the healthy default conductor running (`defaultFailed === false`, pill hidden), latch the primary pack (`packLatched`), and arm the dedicated `autoWakeTimer` to re-attempt the primary pack once eligible.
   - Add a dedicated `autoWakeTimer` / `wakePending` slot (and remaining-ms pause field) separate from `recoveryTimer` / `hasPendingRecovery`:
     - Armed whenever a transient lock prevents `scheduleRecovery` from scheduling an immediate backoff retry (both static-locked transient default failures and `packLatched` transient primary failures). Never armed for permanent failures (`defaultPermanentFailure` or permanent primary latch).
     - Delay calculation: compute `windowReadyAt = (recoveryTimes.length >= RECOVERY_WINDOW_MAX) ? (recoveryTimes[0] + RECOVERY_WINDOW_MS) : 0`, `cooldownReadyAt = (recoveryCount >= RECOVERY_DELAYS_MS.length && lastAutoAttemptAt > 0) ? (lastAutoAttemptAt + LOCK_WAKE_COOLDOWN_MS) : 0`, `delay = Math.max(1000, Math.max(windowReadyAt, cooldownReadyAt) - now)`.
     - Keep `recoveryStateFor` returning `"locked"` while `wakePending` is true in static fallback (pill stays visible so the user can still click manual Retry immediately).
     - Keep `maybeVisibilityRetry` unblocked when only `wakePending` is true; cancel `autoWakeTimer` whenever `maybeVisibilityRetry`, `resetAndRetry`, `scriptChanged`, `engineChanged`, or `stop` runs.
     - Freeze/resume `autoWakeTimer` remaining delay cleanly in `syncVisibility` / pause hooks identically to `recoveryTimer`.
     - On `autoWakeTimer` fire: clear wake slot, prune aged `recoveryTimes`, verify non-permanent and still locked/latched, if still `!autoAttemptAllowed` re-arm for the remaining window expiry, else reset `recoveryCount = 0`, clear transient latches, charge one attempt via `recordAutoAttempt`, record history action (`auto-wake`), and restart recovery.

3. **Diagnostic dump closed `hostReason` and attachment budget telemetry (`dashboard-companion-state-machine.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-frontend-dump-collect.js`):**
   - Extend `recordHistory` and `recoverySnapshot` with optional closed `hostReason` (from the 14-code set; omitted/null when non-host) and include `auto-wake` in the closed history `action` set.
   - Extend `recoverySnapshot` / attachment snapshot with `recoveryWindowUsed` (pruned length of `recoveryTimes`), `recoveryWindowMax` (`RECOVERY_WINDOW_MAX`), and `autoWakePending` (boolean).
   - Update `dashboard-frontend-dump-collect.js` closed allowlists (`cleanHistory`, `cleanAttachment`, and closed code sets) so valid `hostReason` and `auto-wake` pass through verbatim, unknown values degrade to `[redacted]`, older snapshots without the new fields default cleanly (`T1`), and total serialized dump stays `<10000B`.
   - Rebuild bundled frontend assets (`node frontend/build.mjs --install` and `generate-package-assets.py` as required by the repo build pipeline).

4. **Tests & Verification (`frontend-fast-verify-policy-20261213`, `rule.unified-test-wait-criteria`):**
   - Update pinned assertions and add new coverage in:
     - `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.test.ts` (new constants, `init-timeout` now `recoverable: true` + `hostReason: "init-timeout"`, `bridge-timeout` vs `worker-start-timeout` split, strike-cause `hostReason` propagation, `CALL_TIMEOUT_MS` < `HARD_STALL_MS` margin)
     - `agents-plugin-tool/frontend/src/lib/companion-state-machine/update-host.test.ts` (new constants, closed `hostReason` codes on ack/stepUpdate stall, self-budget, handler-throw, protocol/mixer errors)
     - `agents-plugin-tool/internal/wsdashboard/assets/frontend-companion-default-conductor.test.js` (single-charge per cycle, `WINDOW_MAX = 12` surviving 30s healthy resets, healthy-default protection when primary exhausts budget, `autoWakeTimer` firing for both backoff-exhausted lock and window-exhausted lock while keeping `recoveryStateFor === "locked"` and keeping `maybeVisibilityRetry` unblocked, pause/resume freezing wake timer, `hostReason` + attachment budget fields in snapshot)
     - `agents-plugin-tool/internal/wsdashboard/testdata/frontend-dump.test.cjs` (closed `hostReason` allowlist + unknown redaction + `recoveryWindowUsed`/`recoveryWindowMax`/`autoWakePending` + backwards-compatible old-snapshot defaults + `<10000B` budget)
     - `agents-plugin-tool/internal/wsdashboard/testdata/companion-recovery.browser.cjs` (updated closed sets and locked-state pill visibility with `autoWakePending`)
   - Run verification gates:
     - `node frontend/build.mjs --install`
     - `npm run --prefix frontend verify`
     - `python scripts/generate-package-assets.py` (if applicable per repo asset pipeline)
     - `go test ./internal/frontendcontract/...`
     - Targeted untagged Go tests (`frontend_node_suites_test.go`, `frontend_dump_client_test.go`)
     - Targeted browser tests (`go test -tags browser -run 'TestCompanionRecovery|TestFrontendDump' ./internal/wsdashboard`) — no unfiltered `-tags browser` suite.
