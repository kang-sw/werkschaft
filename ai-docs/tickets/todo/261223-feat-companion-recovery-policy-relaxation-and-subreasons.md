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

- **(6750)=a (Owner 2026-12-23; remapped from (6675) to avoid collision with 6674-6749 on origin/develop):** Proceed directly with 4-axis companion recovery policy relaxation and closed diagnostic dump host sub-reason codes, without expanding the Settings UI with user-configurable recovery sensitivity controls.
  - **Rejected:** Option b (defer relaxation until a live diagnostic dump is captured); Option c (also add a recovery sensitivity selector to the Settings UI).

## Open Decision Queue

Last ID: (6756)

- (6751) [open] [policy] Host runtime timeout & strike thresholds and reclassifying `INIT_TIMEOUT_MS` as transient (supersedes `(6546)` permanent init-timeout classification)
  - Context: Under Windows desktop / AhnLab V3 load, `INIT_TIMEOUT_MS=200` (permanent -> zero auto-retries -> immediate popup) and tight runtime tripwires (`HARD_STALL_MS=250`, `SELF_BUDGET_MS=5`, `CALL_TIMEOUT_MS=50`, `STRIKE_LIMIT=3`) trigger false-positive locks. In legacy `pump()`, `CALL_TIMEOUT_MS` must remain at least `100ms` below `HARD_STALL_MS` (`responsiveDeadline` 100ms slices + `stallTolerantDeadline` >10ms jitter re-arm); modern `update-host` uses `HARD_STALL_MS` / `UPDATE_ACK_MS=1000` and `SELF_BUDGET_MS` / `STRIKE_LIMIT`. Genuine deterministic errors (syntax/eval/import/worker-ready failure, bridge hello failure, protocol errors, invalid intent/mixer state, script >65536B, default conductor-requested fallback) stay permanent manual-only.
  - Options:
    - a (Recommended): `INIT_TIMEOUT_MS` `200ms (permanent) -> 1500ms (transient)`, `HARD_STALL_MS` `250ms -> 1000ms` (aligning with `UPDATE_ACK_MS=1000`), `SELF_BUDGET_MS` `5ms -> 15ms`, `CALL_TIMEOUT_MS` `50ms -> 150ms` (`850ms` below `HARD_STALL_MS`), `STRIKE_LIMIT` `3 -> 5`.
    - b: More conservative relaxation — `INIT_TIMEOUT_MS` `200ms (permanent) -> 1000ms (transient)`, `HARD_STALL_MS` `250ms -> 500ms`, `SELF_BUDGET_MS` `5ms -> 10ms`, `CALL_TIMEOUT_MS` `50ms -> 150ms`, `STRIKE_LIMIT` `3 -> 4`.
- (6752) [open] [policy] Rolling 10-minute retry budget, single-charge cycle accounting, healthy-default protection, and automatic lock wake-up (supersedes `(6556)` cap of `6` while preserving `(6556)` `30s` healthy-reset retention of `recoveryTimes`)
  - Context: Transient primary faults currently charge `recoveryTimes` twice per cycle, skip spawning a healthy default conductor once exhausted, and leave continuously visible dashboards locked forever on either window exhaustion or backoff exhaustion (`recoveryCount >= 4` over ~80s when `recoveryTimes.length < WINDOW_MAX`).
  - Options:
    - a (Recommended): Raise `RECOVERY_WINDOW_MAX` `6 -> 12` per 10 min (keeping `(6556)` `30s` healthy reset clearing `recoveryCount` only); charge `recoveryTimes` once per actual recovery restart attempt (never on primary->default safety handoff); always permit safety fallback to the healthy default conductor even when a primary user pack exhausts retries (leaving primary latched while animated default runs); arm an automatic wake-up timer on transient lock waiting `max(oldestChargeAt + 600s, lastAutoAttemptAt + 120s)` (2-min quiet cooldown after backoff exhaustion, window-expiry after window exhaustion), resetting `recoveryCount = 0` on wake fire and pausing cleanly when hidden.
    - b: Keep `RECOVERY_WINDOW_MAX` at `6` per 10 min, applying only single-charge accounting, healthy-default protection, and the 2-min / window-expiry auto-wake timer.
- (6753) [open] [technical] Separate locked-state auto-wake timer slot from silent-backoff `recoveryPending`
  - Dedicated `autoWakeTimer` / `wakePending` slot (reusing existing suspend/resume visibility pause bookkeeping) over reusing `recoveryTimer` (`hasPendingRecovery`) - reusing `recoveryTimer` would cause `recoveryStateFor` to return `""` (hiding the manual Retry pill during multi-minute lock waits) and cause `maybeVisibilityRetry` to early-return instead of permitting immediate tab-return retry after the 15s visibility cooldown.
- (6754) [open] [technical] Closed `hostReason` sub-reason code and attachment budget telemetry in diagnostic dump (`T1`)
  - Pass an explicit closed-code `hostReason` parameter through `fallBack(...)`, `strike(...)`, and `update-host` deps (`bridge-timeout`, `worker-start-timeout`, `init-timeout`, `hard-stall`, `call-timeout`, `self-budget`, `handler-throw`, `protocol-no-duration`, `protocol-error`, `invalid-intent`, `invalid-mixer-state`, `script-oversize`, `bridge-hello-failed`, `worker-ready-failed`) into `recordHistory` and `dashboard-frontend-dump-collect.js`, plus attachment fields (`recoveryWindowUsed`, `recoveryWindowMax`, `autoWakePending`), over parsing free-text warning strings - preserves `(6558)` closed-code redaction discipline, stays within `<10000B` dump budget under `werkschaft.frontend-dump.v1`, and maintains `T1` cross-version compatibility (old collector ignores unknown fields = `T0`; new collector defaults/redacts older dumps = `T1` display-degraded).
- (6755) [open] [announced] Ticket placement, stem, and non-goal scope
  - Per `ticket-conventions` and `rule.hub-role-boundary`, author standalone single-phase `feat` ticket `261223-feat-companion-recovery-policy-relaxation-and-subreasons` in `todo/` (promoting to `ready/` once settled for Home Mac RTM), keeping `.done/` ticket `261222-feat-companion-fsm-recovery-ui-and-dump` immutable and excluding Settings UI sensitivity controls (`(6750)=a`).
- (6756) [open] [announced] Verification gates and test surface updates
  - Per `frontend-fast-verify-policy-20261213` and `rule.unified-test-wait-criteria`, update pinned unit/classic/dump/browser test assertions (`host.test.ts`, `update-host.test.ts`, `frontend-companion-default-conductor.test.js`, `frontend-dump.test.cjs`, `companion-recovery.browser.cjs`) and verify via `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `generate-package-assets.py`, `internal/frontendcontract`, targeted untagged Go tests, and targeted `-tags browser -run` companion recovery tests (no unfiltered browser suite).

## Constraints

- **Legacy loop timeout margin:** In `agents-plugin-tool/frontend/src/lib/companion-state-machine/host.ts`, `CALL_TIMEOUT_MS` must remain at least `100ms` below `HARD_STALL_MS` so `responsiveDeadline` (100ms slices) and `stallTolerantDeadline` (>10ms jitter re-arm) cannot preempt call-timeout detection.
- **Closed-code dump redaction (`(6558)`):** Sub-reason codes must flow as explicit closed enum/code arguments from host call sites (`fallBack`, `strike`, and `update-host` deps) into state-machine history and the dump collector allowlist; never parse free-text error strings or emit raw messages in dumps.
- **Dump size & compatibility (`ai-docs/manuals/release-compatibility.md`):** Keep `werkschaft.frontend-dump.v1` serialized output under the existing `<10000B` budget. Cross-version impact is `T1` (old collector drops unknown fields = `T0`; new collector defaults/redacts older dumps = `T1` display-degraded).
- **Non-goals:** Do not modify `.done/` ticket `261222-feat-companion-fsm-recovery-ui-and-dump`; do not add user-facing recovery sensitivity settings to the Settings UI (`(6750)=a`); do not alter the Variant A pill visual geometry or hidden-stage suppression contract (`(6552)`, `(6553)`).
- **Manuals & test rules:** Comply with `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`), `ai-docs/manuals/release-compatibility.md`, and `frontend-fast-verify-policy-20261213`.

## Phases

### Phase 1: Relax Host & State-Machine Recovery Policy, Add Auto-Wake, and Record Closed Host Sub-Reason Codes

Implement the 4-axis relaxation approved in `(6750)=a` across the companion host (`types.ts`, `host.ts`, `update-host.ts`), state machine (`dashboard-companion-state-machine.js`), diagnostic dump collector (`dashboard-frontend-dump-collect.js`), and their corresponding test suites. Exact numeric constants, rolling-window cap, wake-timer slot mechanics, closed `hostReason` schema, and verification scope will be finalized directly from `## Open Decision Queue` items `(6751)`–`(6756)` upon Owner settlement before `ready/` promotion.
