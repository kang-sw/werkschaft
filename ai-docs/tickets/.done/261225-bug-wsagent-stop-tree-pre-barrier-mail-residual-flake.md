---
title: "wsagent stop-tree 사전 배리어 메일 잔류 테스트 간헐 실패 원인 확정 및 수정"
related:
  261220-feat-session-rail-tree-stop-hold: introduced the StopTree wake latch, newTreeStopFixture, and TestStopTreeWakeOldPreBarrierMailStaysResidual (.done)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e072a25ead69db56
sage-review-completeness-reviewed: e072a25ead69db56
completed: 2026-12-25
---

# Diagnose and Fix Intermittent Failure in TestStopTreeWakeOldPreBarrierMailStaysResidual

## Background

During `#320` verification, `TestStopTreeWakeOldPreBarrierMailStaysResidual` (`agents-plugin-tool/internal/wsagent/stop_tree_wake_test.go:220-280`) failed at line `:269` (`old mail not preserved behind the latch: []`). Re-running on a clean base overlay at `develop` `29068b82e0` (all 32 `#320`-modified Go paths restored to base) reproduced the exact failure in **11/30** runs of `go test -race -run '^TestStopTreeWakeOldPreBarrierMailStaysResidual$'`, proving it is a pre-existing race rather than a `#320` regression.

Read-only source diagnosis (`id:runwaypastedbunchdreamboat`) identified a strong candidate root cause in the test harness rather than production mail loss:

- **What the test asserts (`stop_tree_wake_test.go:220-280`):** The test sleeps the grandchild process (`:225`), sets `grand.pendingSettlement = &settlementRetry{}` (`:226`) as a hold gate, delivers `"old pre-barrier mail"` through the fake mailbox (`:229`), waits via `eventually` for the text to appear in `rec.Mail` (`:230-234`), launches `gatedCascade` parked at the lead's `StopAgentOwner` gate (`:239`, `stop_tree_admission_test.go:25-29`), clears `pendingSettlement` (`:240`), quiesces and checks `Process == false` (`:242`), and after barrier release asserts the mail is still present in `rec.Mail` or `rec.Queued` (`:259-270`) with `treeWakeLatched` still set (`:271`).
- **Why the post-gate region (`:240+`) is safe:** `stopTreeCascade` walks `slices.Reverse(order)` deepest-first synchronously (`stop_tree_ops.go:471-474`), so by the time `gatedCascade` hits `StopAgentOwner(lead)` (`stop_tree_ops.go:497`, `stop_tree_test.go:192-203`), the grandchild's `stopTreeNode` has already completed and invoked `latchTreeWake()` (`stop_tree_ops.go:535,542`), blocking kicks via `canKick` (`runner_conv_input.go:352-358`).
- **Why the pre-gate window (`:226` -> `:239`) races under `-race`:**
  1. `newTreeStopFixture` (`stop_tree_test.go:234-263`) does not override `heartbeat`, inheriting the default fake-harness `heartbeat: 50 * time.Millisecond` (`lead_fake_test.go:1271`), unlike sibling tests that set `heartbeat = time.Hour` (`agent_expiry_test.go:397`, `child_mail_admission_test.go:184`).
  2. When the 50ms ticker (`runner_conv.go:1093`) fires before `gatedCascade` latches the grandchild, `heartbeat()` calls `retryPendingSettlement()` (`runner_conv.go:1359,1383-1389`), which invokes `trySettlement(*pending)`.
  3. An empty `&settlementRetry{}` has `decision == settlementUndecided` (`spawn.go:325,333-344`), hitting the `default` branch that calls `c.completeTurn(s.status, s.errText, s.mark)` = `completeTurn("", "", 0)` (`spawn.go:372-375`), which delegates to `finishTurnSettlement(..., settlementUndecided)` (`spawn.go:414-416,424`), and clears `pendingSettlement = nil` on nil error (`spawn.go:376-378`).
  4. Earlier, `kickInput` took the early return while `pendingSettlement != nil` (`runner_conv_kick_input.go:40-42`) and buffered an inbox signal (`signalInbox()`). Once `heartbeat()` clears `pendingSettlement` while the grandchild is still unlatched, the loop processes the inbox signal, kicks a turn, delivers the mail, and clears `rec.Mail = nil` (`runner_conv_kick_input.go:597,726`). Because `eventually` (`:230-234`) only observes a transient instant where `rec.Mail` is non-empty, `-race` scheduling widens the `:226..:239` window into the 50ms tick, matching the ~11/30 failure rate.
- **Remaining items to verify before concluding test-only vs production:** Confirm `completeTurn("", "", 0)` returns `nil` on an empty retry with no active turn, verify `signalInbox` buffering (`runner_conv.go:1021-1028`, non-blocking send on `c.inboxC`) / `runner_mail_debounce.go` / `doLoop`, and confirm via a deterministic repro whether any production path can drop or consume `rec.Mail` after `latchTreeWake()` (`stop_tree_ops.go:256-269`) is set.
- **Already verified (grounding 2026-12-25):** `configureHeldWorkerHarness` (`worker_test_helpers_test.go:64-77`) builds on `newLeadHarness` and sets no `heartbeat`, so `newTreeStopFixture` (`stop_tree_test.go:234-263`) runs with the `lead_fake_test.go:1271` default of `50 * time.Millisecond` consumed by `runner_conv.go:1093`. `&settlementRetry{}` appears only at `stop_tree_wake_test.go:226` among `*_test.go` files. The pre-gate wait helper `eventually` (`fake_test.go:503-509`) already wraps `wstestutil.Wait`.

## Decisions

- `(7810)` **[technical, auto-confirmed]** Execute diagnosis and fix in a single phase that **must verify root cause first with a deterministic repro** before editing production or test logic: inspect `completeTurn("", "", 0)`, `signalInbox`, `configureHeldWorkerHarness`, and all `rec.Mail = nil` / debounce sites, reproduce the failure deterministically (e.g., with short `heartbeat` or forced `heartbeat()` between `:226` and `:239` under `-race`), and determine whether the bug is strictly a test-harness synchronization bug or includes a production latch/mail-drop race. Apply a production fix only if the deterministic repro demonstrates mail loss after latching.
- `(7811)` **[technical, auto-confirmed]** If diagnosis confirms the 50ms heartbeat / empty `&settlementRetry{}` test-harness race, fix the test deterministically without weakening its invariant: eliminate the unstable heartbeat/retry hold (e.g., disable ambient heartbeat in the fixture/test with `time.Hour` matching `agent_expiry_test.go:397` / `child_mail_admission_test.go:184` and/or use a non-completable hold or explicit latch/causal barrier, plus assert the grandchild is already retired/latched before `:240` clears `pendingSettlement`) while keeping the core assertion that pre-barrier mail stays residual behind the latch across barrier release without waking the tree.
  - `Rejected:` adding retries, looser assertions, or longer sleeps — masks the race and violates unified wait criteria.
- `(7815)` **[technical, auto-confirmed]** Scope the heartbeat pin to this test via a `newTreeStopFixture` option/variant applied before the fixture's `h.start()` (`stop_tree_test.go:239`), or use a non-completable hold, over pinning `heartbeat` inside the shared fixture - the ticker interval is read once at loop start (`runner_conv.go:1093`), so setting `h.opts.heartbeat` after the fixture returns has no effect, and a shared-fixture pin would change ambient settlement retry, `expireIfDue`, and `maybePark` for all 57 fixture reference lines. Either route satisfies `(7811)`; the implementer picks between them at implementation time based on the deterministic repro and records the choice in `### Result`.
  - `Rejected:` pinning `heartbeat` for every `newTreeStopFixture` caller - widens the blast radius beyond the flaky test without a demonstrated need.
- `(7812)` **[announced, auto-confirmed]** Every new or modified wait in `stop_tree*_test.go` must follow `ai-docs/manuals/testing.md` (`rule.unified-test-wait-criteria`: `wstestutil.Wait*`, no new raw `time.Sleep`/`time.After`/deadline loops, OS/CI parity) with `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` green.
- `(7813)` **[announced, auto-confirmed]** Compatibility tier is **T0** (internal `wsagent` runtime/test change with no cross-version protocol, MCP schema, or shared on-disk shape impact; no Compatibility Scenario Sheet row needed unless diagnosis uncovers a cross-version store change, in which case stop and escalate).
- `(7814)` **[announced, auto-confirmed]** Ticket placement: `261225-bug-wsagent-stop-tree-pre-barrier-mail-residual-flake` promoted to `ready/` on `ticket/develop/261225-bug-wsagent-stop-tree-pre-barrier-mail-residual-flake` for `linear_docs` landing onto `develop` and `/lead-run` dispatch (lower priority than `#417`).

## Constraints

- **Required Implementation Conventions manuals (read before editing matching paths):**
  - `agents-plugin-tool/internal/` -> `ai-docs/manuals/release-compatibility.md`
  - `agents-plugin-tool/` -> `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`
- **Unified Go test wait criteria:** No new raw `time.Sleep`, `time.After`, `time.NewTimer`/`NewTicker`, `time.Now().Add` deadline loops, or positive-budget `WaitFor`/`Deadline`; use `wstestutil.Wait*` and causal barriers. `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass.
- **Preserve stop-tree semantics:** Pre-barrier mail claimed before the latch must remain residual in `rec.Mail` / `rec.Queued` behind `treeWakeLatched` across barrier release without waking the tree, while mail signaled strictly after the latch still clears the latch and wakes normally.
- **No `#320` coupling:** Confirmed pre-existing at `develop` `29068b82e0`; do not touch `#320` code paths.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- cd128802f2 (2026-12-20, commit): "Wake boundary: per-conv atomic latch set before and inside each retirement (so the loop pre-request inbox drain cannot restart it) suppresses residual inbox/exec/child-report kicks at canKick/kickInpu" — bearing: constrains
- 79500f10da (2026-12-20, commit): "Why barrier+seals over extending the per-node latch: the latch arms only at each node's retirement, so a fresh send to an already-stopped leaf (or an automatic wake of an asleep child during safe-only" — bearing: constrains
- 683a27c3a7 (2026-12-20, commit): "Why a gated fake treeExecJobs plus held-worker harness: production StopTree fences agent admission before settling spawns and retires leaf-to-root in each loop, so deterministic barriers at StopAgentO" — bearing: supports
- fa52644bc1 (2026-12-20, commit): "Why snapshot-at-drain over re-checking membership later: every genuine admission notes its seal under wmu+c.mu (Send, PageInput, cron), so the drain-point snapshot under the same locks is exactly th" — bearing: constrains
- 0bb95c3b59 (2026-12-20, commit): "Governing constraint: R2 Important on 261220 — a partial durable claim that excluded a pre-barrier refused cron preserved the barrier-fresh seal of a fresh operator input already delivered under a tre" — bearing: constrains
- d88d3ff746 (2026-12-20, commit): "Root cause: clean-success setups slept grandchild then child process-by-process and relied on settleRoot()'s poll (turn/held/queued/mail/inbox + SafeStop) to prove the lead idle." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | stop_tree_wake_test.go:220-280 plus fixture stop_tree_test.go:234-263 if the heartbeat pin lands there; production files under agents-plugin-tool/internal/wsagent/ only if the repro proves post-latch mail loss |
| scope.surface | internal | test-harness change expected; any conditional production fix stays inside package wsagent per (7813) T0 |
| scope.new_public_symbol | no | none planned; helpers stay unexported test code |
| scope.new_type_contract | no | none; settlementRetry spawn.go:333-344 and treeStopFixture stop_tree_test.go:224-229 reused |
| scope.test_surface | existing | stop_tree_wake_test.go, stop_tree_test.go, stop_tree_admission_test.go |
| complexity.reuse_points | confirmed | heartbeat time.Hour pin precedent agent_expiry_test.go:397 and child_mail_admission_test.go:184; gatedCascade stop_tree_admission_test.go:25-31; eventually wraps wstestutil.Wait fake_test.go:503-509; latchTreeWake stop_tree_ops.go:256-269 |
| complexity.side_effect_risk | moderate | newTreeStopFixture and newLoneTreeStopFixture are referenced on 57 lines across stop_tree_test.go, stop_tree_guard_test.go, stop_tree_admission_test.go, stop_tree_http_test.go, stop_tree_wake_test.go; pinning heartbeat in the shared fixture changes ambient settlement retry for all of them |
| risk.correctness | moderate | diagnosis must distinguish the test-harness heartbeat race from a production post-latch mail drop across rec.Mail clear sites runner_conv_kick_input.go:597,726, compaction_cap_fence.go:204, durable_steer.go:127, queued_mail_steer.go:165, session_migration_execute.go:426,452, session_migration_startup.go:247 |
| risk.fit | low | time.Hour heartbeat pin is an established pattern in more than 40 wsagent test sites, e.g. agent_collection_quota_test.go:35, board_sidecar_recovery_test.go:295 |
| risk.test | moderate | 11/30 -race failure rate at develop 29068b82e0; acceptance needs -count=50 under -race plus TestTestwaitRatchet and TestWindowsTestStaticGuards |
| risk.security_or_contract | low | (7813) T0: no MCP schema, cross-version protocol, or shared store shape change |

## Phases

### Phase 1: Confirm root cause with deterministic repro and fix TestStopTreeWakeOldPreBarrierMailStaysResidual

**Diagnosis (first, before editing):**
1. Inspect `completeTurn`, `signalInbox`, `configureHeldWorkerHarness`, `runner_mail_debounce.go`, and all production `Mail = nil` sites (`rec.Mail = nil` at `runner_conv_kick_input.go:597,726`, `compaction_cap_fence.go:204`, `durable_steer.go:127`, `session_migration_execute.go:426,452`, `session_migration_startup.go:247`; record-copy `next.Mail = nil` at `queued_mail_steer.go:165`) to confirm how `&settlementRetry{}` behaves under `heartbeat()` and rule out any post-latch mail drop.
2. Build a deterministic repro confirming the exact failure mechanism (e.g., triggering `heartbeat()` or shortening heartbeat between `stop_tree_wake_test.go:226` and `:239` under `-race`, and instrumenting `rec.Mail = nil` to verify whether clearing happens before or after `latchTreeWake()`).
3. Record the confirmed verdict (test-harness synchronization bug vs production latch bug) in `### Result`.

**Fix & regression coverage:**
4. If confirmed test-harness-only:
   - Fix `TestStopTreeWakeOldPreBarrierMailStaysResidual` so the pre-latch hold cannot be cleared prematurely by ambient heartbeat, and assert the grandchild is already latched before clearing `pendingSettlement` at `:240`. Per `(7815)`, apply any heartbeat pin through a test-scoped `newTreeStopFixture` option/variant set before `h.start()` (`stop_tree_test.go:239`), or use a non-completable hold; extend it to sibling tests in `stop_tree_wake_test.go` / `stop_tree_admission_test.go` only if they share the same unpinned 50ms heartbeat + empty `&settlementRetry{}` hold anti-pattern (grounding found `&settlementRetry{}` only at `stop_tree_wake_test.go:226`).
   - Ensure any new/modified waits comply with `wstestutil.Wait*` (`ai-docs/manuals/testing.md`).
5. If diagnosis instead uncovers a genuine production mail-loss race after `latchTreeWake()` is set:
   - Proceed per `(7810)`: fix the production latch/mail-preservation bug in `agents-plugin-tool/internal/wsagent/` and add a deterministic unit test reproducing the post-latch race without relying on ambient timers. Stop and escalate only if the fix needs a cross-version store/protocol change (`(7813)`).

**Verification:**
- Run `go test -race -count=50 -run '^TestStopTreeWakeOldPreBarrierMailStaysResidual$' ./internal/wsagent/` via `exec.locked` in `agents-plugin-tool/` (50/50 pass, 0 failures).
- Run `go test -race -count=10 -run '^TestStopTree' ./internal/wsagent/` and full `go test -race ./internal/wsagent/...` via `exec.locked` in `agents-plugin-tool/`.
- Run `go test -run 'TestTestwaitRatchet|TestWindowsTestStaticGuards' ./internal/wstestutil/` in `agents-plugin-tool/` (both tests live in `internal/wstestutil`: `testwait_guard_test.go:98`, `wstestutil_test.go:206`; the `./internal/wsagent/...` run does not execute them).

**Completion:** Phase 1 is done when the diagnosis verdict, the repro evidence, and every verification command above (all passing) are recorded in `### Result`.

### Result (46d302f28d) - 2026-12-25

**Verdict: test-harness synchronization bug; no production post-latch mail loss.**

- **Deterministic repro** (scratch test, not committed): forcing one `grand.heartbeat()` between the pre-barrier mail claim and `gatedCascade` produced `pendingSettlement cleared=true, treeWakeLatched=false`, then `Process=true, rec.Mail=[]`, on every run.
  - Path: `heartbeat` -> `retryPendingSettlement` -> `trySettlement` default branch -> `completeTurn("", "", 0)` returns nil and clears the hold.
  - The loop's `inboxC` gate (`runner_conv.go`, disabled only while `pendingSettlement != nil`) reopens, and `inboxChanged` -> `kick` -> `canKick` admits a processless start because the grandchild is not yet latched.
  - `kickInput` delivers the mail in the new turn and clears `rec.Mail` only inside the post-send checkpoint (`runner_conv_kick_input.go:597,726`).
  - This is legitimate pre-latch delivery, not a drop. The 50ms default heartbeat (`lead_fake_test.go`) made it race the cascade.
- **Fix** (`stop_tree_test.go`, `stop_tree_wake_test.go`; test-only, T0):
  - Following (7815), `newTreeStopFixture` takes a variadic `treeStopFixtureOption` applied before `h.start()`. Only `TestStopTreeWakeOldPreBarrierMailStaysResidual` opts into `withoutAmbientHeartbeat` (`time.Hour`); the other fixture callers are unchanged. A non-completable hold was rejected because the fixture binds exec, so even an `awaitExec` hold would retry on heartbeat.
  - The test now asserts the hold is still set and the grandchild is already latched before clearing `pendingSettlement`. It then forces one `heartbeat()` behind the latch to prove ambient heartbeat cannot deliver residual mail post-latch.
  - All existing assertions are kept unchanged: mail preserved, latch intact, genuine send wakes.
- **Verification:**
  - `go vet ./internal/wsagent/` (local): clean.
  - `go test -race -count=50 -run '^TestStopTreeWakeOldPreBarrierMailStaysResidual$' ./internal/wsagent/` (wsl-build): ok, 0 `--- FAIL`/`DATA RACE`/`panic`.
  - `go test -race -count=10 -run '^TestStopTree' ./internal/wsagent/` (wsl-build): ok, 0 `--- FAIL`/`DATA RACE`/`panic`.
  - `go test -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil/` (local): PASS.
  - The full-package `go test -race ./internal/wsagent/...` was not run: Owner policy (7569)=a requires lead approval for mega-package `-race`, and the lead declined it as unnecessary for a test-only change.
- **Review:** lite (lead-selected) over `cdb516b296..46d302f28d`: clean. Receipt recorded. The reviewer confirmed the pre-latch consumption is legitimate delivery and that the fix does not mask post-latch loss.
