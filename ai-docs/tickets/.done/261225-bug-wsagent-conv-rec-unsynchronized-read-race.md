---
title: wsagent conv.rec 미동기화 구조체 복사 데이터 레이스 수정 및 정적 가드 추가 (#384)
related:
  261225-feat-compaction-dialog-hygiene-overflow-and-retry-resilience: shares pooled_compaction.go only; sequence after Main_L4 finishes Phase 1 and Phase 2 items 3-4
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a6f8213c60f380fa
sage-review-completeness-reviewed: a6f8213c60f380fa
completed: 2026-12-25
---

# Fix unsynchronized conv.rec struct-copy data races in wsagent and add AST guard

## Background

`go test -race` on `TestCompactionTimingCommitsPendingAccountSlotAllHarnesses/agy_dashboard_compact_commits_pending_slot` (`agents-plugin-tool/internal/wsagent/account_slot_restart_failover_test.go:634-696`) surfaces a real production data race inside `internal/wsagent`:

- **Unsynchronized read:** `internal/wsagent/compaction_events.go:302` calls `workflowModeIntentOf(c.rec)` (and reads `c.rec.Backend`) on the conversation actor goroutine inside `compactEvent(CompactEnd)` (invoked from `finishExternalSessionRotation` at `compaction_rotate.go:436`) without holding `c.mu`. Because `workflowModeIntentOf(rec Record)` (`workflow_mode_apply.go:38`) takes `Record` by value, the call copies the entire `c.rec` struct.
- **Concurrent outside-actor writes:** `conv.rec` is documented as guarded by `c.mu` (`runner_conv.go:185-186`). `Runner.Send` writes `c.rec.Sends` (`runner_operations.go:364`) and `c.rec.LastActiveAt` (`runner_operations.go:387`) inside `enqueueInputLocked` under `c.wmu` -> `c.mu` (`runner_operations.go:300-301`). Other outside-actor writers also mutate `c.rec.Sends` / `c.rec.LastActiveAt` under `c.mu` (`cron_seams.go:118`, `exec_seams.go:473,477`, `quota_continuation.go:484`, `router_silent.go:449`, `visibility.go:173`, `runner_events_turn.go:447` via `setStatus`, `durable_settle.go:153-170`), and `harness_switch.go:471-507,521-532` mutates `Backend`, `Model`, and `SessionID` under `c.mu`.

The package already defines the canonical fix pattern at `runner_conv_input.go:384-386` ("Send stamps c.rec.Sends/LastActiveAt from outside the loop under mu, so the loop reads the record through a copy taken under mu") via `rec := c.record()` (`runner_conv_state.go:293-300`), which locks only `c.mu`, shallow-copies `Record`, and clones slices. Every write to `PendingWorkflowMode` (`workflowModeIntent`, `record.go:338`) replaces the pointer wholesale or sets it to `nil` (`workflow_mode_apply.go:307,315,335,342,397`, `compaction_rotate.go:376,383`, `harness_switch.go:555`) with no in-place pointee mutation, so `c.record()` is race-free without cloning the intent struct.

An exhaustive audit of non-test `agents-plugin-tool/internal/wsagent/*.go` found **13 Class C unsynchronized whole-struct `c.rec` copy / `&c.rec` pass sites** across 10 files (6 `workflowModeIntentOf(c.rec)` compaction/restore sites + 6 active sibling actor-path sites + 1 latent `pooled_compaction.go:182` site).

## Decisions

Last ID: 7735

- (7730) [technical] Fix all 13 verified Class C unsynchronized `c.rec` whole-struct copy / `&c.rec` pass sites in `agents-plugin-tool/internal/wsagent/` in one Phase 1 change using `rec := c.record()` snapshots taken under `c.mu` (matching `runner_conv_input.go:384-386`), over patching only `compaction_events.go:302` — all 13 sites share the exact same production race class and fixing every Class C site enables a zero-hole package-wide AST guard. Exact Class C sites:
  - Compaction / `workflowModeIntentOf` group (6 sites):
    1. `compaction_events.go:234` (`compactEvent`, `CompactFailed`): `workflowModeIntentOf(c.rec)` -> `workflowModeIntentOf(c.record())`.
    2. `compaction_events.go:302` (`compactEvent`, `CompactEnd`, reported site): snapshot `rec := c.record()` and use `workflowModeIntentOf(rec)` and `c.r.durableProcess(rec.Backend)` from the same snapshot.
    3. `compaction_events.go:322` (`appendRestoreInstructions`): `workflowModeIntentOf(c.rec)` -> `workflowModeIntentOf(c.record())`.
    4. `compaction.go:109` (`restorePendingCompaction`, called on actor at `runner_events_process.go:151`): `workflowModeIntentOf(c.rec)` -> `workflowModeIntentOf(c.record())`.
    5. `compaction_idle.go:342` (`compactIdle`, already uses `c.record()` at `:115` and `:122`): `workflowModeIntentOf(c.rec)` -> `workflowModeIntentOf(c.record())`.
    6. `compaction_turn_cut.go:203` (`recordDurableCutCheckpoint`, called from `compaction_events.go:309`): `workflowModeIntentOf(c.rec)` -> `workflowModeIntentOf(c.record())`.
  - Sibling actor-path whole-struct / `&c.rec` sites (6 active + 1 latent):
    7. `runner_recovery.go:363` (`restartIfDue`): `execNotBound(c.rec)` -> `execNotBound(c.record())`.
    8. `runner_recovery.go:419` (`restartProcess`): `execNotBound(c.rec)` -> `execNotBound(c.record())`.
    9. `auth_refresh.go:211` (`recycleStaleChild`, called via actor kick `runner_conv_kick_input.go:48`): `execNotBound(c.rec)` -> `execNotBound(c.record())`.
    10. `agy_watchdog.go:240` (`headerlessStall`, actor heartbeat): snapshot `rec := c.record()` and use `newAgyLog(rec)` and `rec.SessionID` at `:242`.
    11. `visibility.go:45` (`setHidden`, runs on actor via `r.act` -> `c.do` at `runner_operations_control.go:667` and `visibility.go:194-199` without `c.mu`): snapshot `rec := c.record()` and pass `retiredByMoveError(rec.ReplyID, &rec)` (using `rec` for sibling field reads in `:45-52`).
    12. `unanswered_continuation.go:109,114` (`compactNativeContinue`, actor kick path): take a pre-call `c.record()` snapshot for the `rec.Parent` / `rec.TurnOpen` reads at `:109`, and take a second `rec := c.record()` **inside** the `admitInput` write closure immediately before `input.current(&rec)` at `:114`, so the admission-time staleness check keeps evaluating the record at admission exactly as today (see (7731)).
    13. `pooled_compaction.go:182` (`pooledSummaryEnabled`, latent): replace bare `c.rec` value pass with `c.record()`.
  - Rejected: patching only `compaction_events.go:302` (leaves 12 sibling production races exposed and blocks a clean package-wide guard); introducing a dedicated `conv.pendingWorkflowIntent()` helper (redundant with `c.record()`, which already handles `PendingWorkflowMode` safely and covers `execNotBound`, `newAgyLog`, `retiredByMoveError`, `input.current`, `rec.Backend`, and `rec.SessionID`).
- (7731) [technical] Preserve lock ordering (`r.mu` / `c.wmu` -> `c.mu`) and deadlock freedom: `c.record()` acquires and releases only `c.mu` (`runner_conv_state.go:293-300`), never `c.wmu` (which spans `persistRecord` disk I/O). Never call `c.record()` inside any `c.mu`-held callback (`c.update`, `c.setStatus`, `commitDurableRecordIf` `stage`/`done` at `runner_durable.go:265-273`, `commitRecordPublishAfterPersist` `stage`). Calling `c.record()` under `c.inputMu` (inside `c.admitInput`'s write closure, `worktree_release.go:363-371`) is permitted: `c.inputMu -> c.mu` is the documented lock order (`runner_conv.go:813-818` "only c.mu is ever taken under it"; `supervisor.go:595-605` `superviseSnapshot`; `worktree_release.go:350-352` `noteReleased`; commit `e72035b295`). At `unanswered_continuation.go:109-118`, take the snapshot consumed by `input.current` inside the `admitInput` write closure immediately before `input.current(&rec)`, because `input.current` (`unanswered_continuation.go:72-79`) is the admission-time staleness guard behind `errContinuationChanged`; the `:109` scalar reads use a separate pre-call `c.record()` snapshot.
  - Rejected: acquiring `c.wmu` for read snapshots (unnecessary contention against disk persistence); a single `c.record()` snapshot taken before `sendStandalonePrompt` and reused inside the closure (widens the staleness window of the admission check across `checkStoredHarness` / `commitRecordPublishAfterPersist(clearHolderIdle)` / `heldInternalWorker` at `runner_process.go:62-80`).
- (7732) [technical] Add a (file, funcName)-keyed Go AST static guard test in `agents-plugin-tool/internal/wsagent/` (zero line-number allowlists) that enforces:
  1. Zero non-test calls to `workflowModeIntentOf(<x>.rec)` anywhere in `internal/wsagent/` (no allowlist exemptions).
  2. Zero non-test whole-struct `c.rec` value passes/copies (`fn(..., c.rec, ...)`, `:= c.rec`, `= c.rec`, `return c.rec`) or `&c.rec` address-of expressions outside verified synchronized contexts: functions holding `c.mu.Lock()` / `c.mu.TryLock()`, `*Locked` helpers, callbacks passed to `c.update` / `c.setStatus` / `commitDurableRecordIf` / `commitRecordPublishAfterPersist`, and a minimal (file, funcName) allowlist covering verified Class B pre-publish sites (`codex_shard.go`, `steer_coverage.go`, `unanswered_recovery.go`, `runner_conversation.go`) and caller-locked Class A helpers (`harness_switch.go`, `runner_conv_state.go`). Plain scalar field reads (e.g., `c.rec.Lead` on actor) are out of scope for this guard.
  - Grounded allowlist pairs (2026-12-25): Class B `(codex_shard.go, configureShard)`, `(steer_coverage.go, restoreSendCoverage)`, `(unanswered_recovery.go, recoverUnanswered)`, `(runner_conversation.go, startConvInternal)`; Class A `(harness_switch.go, applySwitchSettings)` (callers lock `c.mu` at `harness_switch.go:444,655`). `runner_conv_state.go` sites sit in `stateWithKeyCheck`, `record`, and `update`, which take `c.mu` themselves; allowlist them only if the guard's lock detection cannot see that hold. Callback exemptions are scoped to the func literal's own range, not the enclosing func (`compactEvent` and `compactIdle` also contain `c.update` / `c.setStatus` literals).
  - Rejected: line-number allowlists (brittle under unrelated edits); comment-only convention (existing comment at `runner_conv_input.go:384-386` failed to stop these 13 regressions); banning scalar field reads (excessive false positives on actor-owned immutable fields).
- (7735) [technical] The (7732) guard is fail-closed and region-scoped: the `c.mu` exemption covers only sites lexically between a `c.mu.Lock()` / successful `c.mu.TryLock()` and the matching `c.mu.Unlock()` (or after `defer c.mu.Unlock()`), not the whole enclosing func; an `Unlock` inside a block that ends in `return` does not close the region on the fall-through path (existing cases: `account_slots_conversations.go:196-217` early-return unlocks, `runner_park.go:885` `TryLock`); callback exemptions cover only the func literal passed to the listed callee; any site the guard cannot classify fails. Violations are hard test failures whose message names the file, func, and `c.record()` fix. The guard test carries negative fixtures proving a bare `c.rec` copy after `c.mu.Unlock()` in a lock-containing func, and a bare copy beside a `c.update` literal in the same func, both fire.
  - Rejected: function-wide "contains `c.mu.Lock`" exemption (fails open for copies after `Unlock`).
- (7733) [technical] Add deterministic, sleep-free `-race` regression tests in `agents-plugin-tool/internal/wsagent/` using `wstestutil` barriers/signals only (`ai-docs/manuals/testing.md`): drive `c.compactEvent(CompactEnd)` (with a non-nil `PendingWorkflowMode` intent so `:302` evaluates) and representative sibling Class C paths concurrently with `runner.Send` (and another outside-actor writer such as `DeliverCron` / `setHidden` where practical) using explicit start barriers (`wstestutil.WaitSignal` / channel handshakes), and verify `TestCompactionTimingCommitsPendingAccountSlotAllHarnesses` passes cleanly under `go test -race -count=5`.
  - Rejected: sleep-based timing loops or new `TestTestwaitRatchet` baseline rows (forbidden by `ai-docs/manuals/testing.md`).
- (7734) [announced] Compatibility tier: **T0 transparent** (`AGENTS.md` Compatibility Tiers, `ai-docs/manuals/release-compatibility.md`). Purely internal Go mutex synchronization inside `internal/wsagent/` with zero wire, MCP tool/schema, store format, tracker event, or manifest surface changes; no release-compatibility scenario-sheet row is required.

## Constraints

- **Delegation Gate:** Multi-file (`>2`) concurrency change — requires `ticket-worker-elevated` (`AGENTS.md` Delegation Gate).
- **Sequencing & Overlap:** Post-cutover queue. Shares `pooled_compaction.go` only with `261225-feat-compaction-dialog-hygiene-overflow-and-retry-resilience` (Main_L4 Phase 1 + Phase 2 items 3–4); land after Main_L4 completes or rebase `pooled_compaction.go` cleanly.
- **Unified Test Wait Criteria (`ai-docs/manuals/testing.md`):** Every new or modified test must use `wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`; no `time.Sleep`, `time.After`, raw `time.NewTimer`/`NewTicker`, or new `TestTestwaitRatchet` baseline rows. `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- **Performance (`ai-docs/manuals/performance.md`):** Snapshot reads acquire only `c.mu` via `c.record()`, never `c.wmu`.
- **Deadlock Freedom:** Never invoke `c.record()` inside `c.mu`-held callbacks; invoking it under `c.inputMu` (the `admitInput` write closure) is allowed because `c.inputMu -> c.mu` is the documented order (`runner_conv.go:813-818`).
- **Implementation Conventions (`AGENTS.md`):** Read matching manuals before editing (`ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- c3a4f26e6d (2026-11-29, commit): "Fix follows the existing convention documented in sendWithSender: loop reads rec through conv.record(), never bare." — bearing: supports
- 22f4399816 (2026-11-25, commit): "copy Record under mu in compaction config reads" — bearing: supports
- 1793cab621 (2026-11-22, commit): "TestLeadRejoinOfAWrappedRingTrustsATurnBoundary has a data race: - Write side: Runner.send writes c.rec.Sends under c.mu" — bearing: supports
- 261215-fix-lead-compaction-restart-deadlock-and-budget (2026-12-15, commit 9e7ee37e27): "c.setStatus for c.turn, and c.record().PendingCompaction so loop goroutines never Goexit" — bearing: supports
- 261127-refactor-split-oversized-multi-responsibility-files (2026-11-29, commit e72035b295): "Preserved all lock hierarchies (wmu -> mu, inputMu -> mu, regMu leaf-only), atomic mirrors, and lock/trap comments verbatim" — bearing: supports
- 261224-refactor-split-wsagent-compaction (2026-12-24, commit 0017765561): "Performed the Phase 1 mechanical verbatim T0 split specified by ticket 261224-refactor-split-wsagent-compaction." — bearing: supports
- 261224-feat-bundle-caller-and-lead-tier-routing (2026-12-24, commit 297d9e6db9): "Pooled compaction iterates TierHarnesses as simulated caller harnesses" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | 10 production files in agents-plugin-tool/internal/wsagent (compaction_events.go, compaction.go, compaction_idle.go, compaction_turn_cut.go, runner_recovery.go, auth_refresh.go, agy_watchdog.go, visibility.go, unanswered_continuation.go, pooled_compaction.go) plus new test files |
| scope.surface | internal | unexported conv methods only; c.record at runner_conv_state.go#L293-L300 reused |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none |
| scope.test_surface | new-files | new TestConvRec race tests and AST guard test in internal/wsagent; existing TestCompactionTimingCommitsPendingAccountSlotAllHarnesses at account_slot_restart_failover_test.go#L634 |
| complexity.reuse_points | confirmed | conv.record runner_conv_state.go#L293-L300; canonical pattern runner_conv_input.go#L384-L386; commitDurableRecordIf done callback runner_durable.go#L264-L273 |
| complexity.side_effect_risk | moderate | snapshot reads replace live actor reads at 13 sites; admission-time input.current check keeps its snapshot inside the admitInput closure per (7731); record clones only ExtChatAccess and MCPExtChatAccess so shared pointers rely on replace-only writers |
| risk.correctness | moderate | concurrency change across 13 sites; lock order wmu -> mu and inputMu -> mu must hold; guard exemptions must be scoped to callback literal ranges because compactEvent and compactIdle also contain c.update and c.setStatus literals |
| risk.fit | low | follows documented c.mu guard runner_conv.go#L181-L186 and prior same-class fixes c3a4f26e6d and 22f4399816 |
| risk.test | moderate | deterministic sleep-free race tests required by testing.md; AST guard must classify 98 existing whole-struct c.rec sites without false positives |
| risk.security_or_contract | low | T0 internal mutex discipline per (7734); no wire, schema, or store change |

## Phases

### Phase 1: Synchronize all Class C `conv.rec` reads, add deterministic `-race` tests, and add AST static guard

1. **Synchronize all 13 Class C sites (`(7730)`, `(7731)`):**
   - Replace bare `workflowModeIntentOf(c.rec)` with `c.record()` snapshots at `compaction_events.go:234`, `:302` (reusing the same `rec` snapshot for `rec.Backend`), `:322`, `compaction.go:109`, `compaction_idle.go:342`, and `compaction_turn_cut.go:203`. The bare scalar/pointer reads at `compaction_events.go:310,315` (`c.rec.Backend`, `c.rec.PendingCompaction`) stay out of guard scope ((7732)); reusing the `:302` snapshot there is optional.
   - Replace bare `c.rec` / `&c.rec` passes with `c.record()` snapshots at `runner_recovery.go:363`, `runner_recovery.go:419`, `auth_refresh.go:211`, `agy_watchdog.go:240` (reusing `rec.SessionID` at `:242`), `visibility.go:45` (`retiredByMoveError(rec.ReplyID, &rec)`), `unanswered_continuation.go:109,114` (pre-call `c.record()` snapshot for the `:109` reads; a second `rec := c.record()` inside the `admitInput` write closure immediately before `input.current(&rec)`), and `pooled_compaction.go:182`.
   - Grounded (2026-12-25): neither `retiredByMoveError` (`session_redirect_index.go:325-345`, reads only `RetiredNonRecoverable` / `RedirectTo`) nor `continuationInput.current` (`unanswered_continuation.go:72-79`, reads only `UnansweredInputs` via `matchesUnanswered`) mutates its `*Record` argument, so passing `&rec` of a `c.record()` snapshot is behavior-identical; keep it that way.
2. **Add deterministic `-race` regression tests (`(7733)`):**
   - Name every new regression test `TestConvRec*` so the verification `-run` filter selects it.
   - Add sleep-free, `wstestutil`-barrier-synchronized `-race` tests exercising `c.compactEvent(CompactEnd)` (with a populated `PendingWorkflowMode` intent) and sibling Class C paths concurrently with `runner.Send`.
3. **Add AST static guard (`(7732)`):**
   - Add a `(file, funcName)`-keyed Go AST test in `agents-plugin-tool/internal/wsagent/` banning all bare `workflowModeIntentOf(<x>.rec)` calls and all unallowlisted bare `c.rec` whole-struct / `&c.rec` passes/copies in non-test files, with an actionable failure message pointing to `c.record()`; region-scoped, fail-closed exemptions and negative fixtures per (7735).
4. **Verification (run heavy `-race` suites in `exec.locked`):**
   - `go test -race -count=5 -run 'TestCompactionTimingCommitsPendingAccountSlotAllHarnesses|TestConvRec' ./internal/wsagent/...`
   - `go test -race ./internal/wsagent/...`
   - `go test -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil/` (both live in `internal/wstestutil`: `testwait_guard_test.go:98`, `wstestutil_test.go:206`)
   - `go vet ./internal/wsagent/...`

### Result (a712bfc852) - 2026-12-25

Landed on `impl/develop/duke-grope-brook`, range `29068b82e0..a712bfc852`:

- `34d07f2bf4`: the 13 Class C sites from (7730) now read through `c.record()`. All 13 cited line numbers were re-verified unchanged after the 261225 compaction-hygiene merge. At `compaction_events.go` CompactEnd, a single `rec` snapshot feeds both `workflowModeIntentOf` and `durableProcess(rec.Backend)`. In `compactNativeContinue`, one `c.record()` snapshot is taken before the call, and a second inside the `admitInput` write closure for `input.current(&rec)`, per (7731). `setHidden` uses one snapshot for `ReplyID`, `Lead` and `HolderID`.
- `94a285001e`: `conv_rec_guard_test.go` adds `TestConvRecStaticGuard`, a stdlib go/types AST guard keyed by (file, func) with no line numbers. It bans `workflowModeIntentOf(<x>.rec)` outright. Every other whole-struct `conv.rec` use is exempt only in a lexical `c.mu` region (Lock/TryLock/defer, early-return Unlock keeps the region), inside a callback literal passed to `update`/`setStatus`/`commitDurableRecordIf`, in a `*Locked` helper, or on the 5-pair allowlist from (7732). Unresolved receivers fail closed, and a stale allowlist entry fails the test. `TestConvRecStaticGuardFixtures` adds the negative and positive fixtures required by (7735).
- `913bb7013e`: `conv_rec_race_test.go` adds three sleep-free `-race` regressions: `TestConvRecCompactEndWorkflowIntentRacesSend`, `TestConvRecRestorePendingCompactionRacesSendAndCron` and `TestConvRecCompactFailedKeepsQueuedIntentWhileSendRaces`. Each parks the actor at a channel barrier with `wstestutil.WaitSignal`, then races it against `Runner.Send` / `DeliverCron` bursts. Reverting a fixed site produces DATA RACE (`:302` in 5/5 processes).
- Review repair, from Round 1 correctness Important: a value-receiver method call on `conv.rec` is also a whole-struct copy (e.g. `curl_access.go:73` `c.rec.topLevelInteractiveLead()` on every turn).
  - `7ecf1999f0` fixed 11 more method-selection sites with `c.record()`.
  - `1dda411657` extended the guard to value- and pointer-receiver method selections, made break/continue/goto/label flow fail closed (loop-head fixpoint), dropped the `commitRecordPublishAfterPersist` callback exemption (its stage runs with `c.mu` released), and added prefixed helper names, `t.Parallel()`, and a cross-reference from `conv_do_scan_test.go`.
  - `a712bfc852` renamed the misnamed `settleCutoverLocked` (runs on the loop via `c.do` without `c.mu`) to `settleCutoverOnLoop` and reads its `handedOff()` through `c.record()`.
  - Final guard counts: lock-region 101, callback-literal 3, locked-helper 10, allowlist 9 sites, violation 0.

Verification (head `a712bfc852`, `exec.locked`, per-suite logs grepped for `--- FAIL`):
- `go vet ./internal/wsagent/...`: clean, 0 warnings.
- `go test -race -count=5 -run 'TestCompactionTimingCommitsPendingAccountSlotAllHarnesses|TestConvRec' ./internal/wsagent/...`: ok.
- `go test -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil/`: ok.
- Full `go test -race -timeout 45m ./internal/wsagent/...`: no DATA RACE in any run. The package needs more than Go's default 10m `-timeout` under `-race` on this machine. The only failures were load or pre-existing flakes, each with evidence:
  - `TestEphemeralCallLogT12...`: wall-clock 30/80ms `StartupTimeout`; it hung once on an unbounded `<-firstStarted` at `ephemeral_log_test.go:477`. No `ephemeral*` file is in the diff, and it passes 10/10 in isolation.
  - `TestStopTreeWakeOldPreBarrierMailStaysResidual`: fails 6/8 with base `29068b82e0` production files and 3/8 at HEAD, so it predates this ticket.
  - `TestBoardSidecarReplacementReleaseQueuesNoSyntheticWakes`, `TestCapabilityGrantConcurrentGrantRevokeAndLower` (a `git rev-parse` segfault), `TestResidentMailWatchDoesNotLeakOnRapidCloseOrPark` and `TestClaudeWorkerSteerSources`: each failed once under a load average of about 27 and passes 10/10 (or 3/3) in isolation under `-race`.

Review: full (correctness, fit, test and performance, all `:large`) over `29068b82e0..913bb7013e`. Fit, test and performance were clean with minor items. Correctness raised 1 Important, which was repaired. Round 2 correctness over `913bb7013e..a712bfc852` was clean, with 2 minor items deferred: the `*Locked` exemption is still name-based, and `methodOn` treats a nil method lookup as a field read, which cannot happen in a package that compiles.



## Resolution (2026-12-25)

13 Class C + 13 method-selection conv.rec sites read via c.record(); go/types AST guard and -race regressions added
