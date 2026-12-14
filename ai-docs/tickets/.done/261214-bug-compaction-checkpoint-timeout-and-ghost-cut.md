---
title: "컨텍스트 압축 체크포인트 타임아웃·유령 기록 불일치 및 실패 배지 오류 문구 누락 수정"
related:
  261214-refactor-wsauditstore-metadata-retention-and-timeslice: complementary — removes upstream Store.run() retention stall; this ticket fixes checkpoint timeout budget, timeout-rollback atomicity, and missing CompactFailed pill text
  261214-bug-compaction-badge-split-after-slow-rotation: merge overlap in finishExternalSessionRotation (cut.At refresh); not a landing prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cd9c1ad3f1e986dd
sage-review-completeness-reviewed: cd9c1ad3f1e986dd
completed: 2026-12-14
---

# Fix compaction checkpoint commit timeout, ghost audit cut on rollback, and no-text CompactFailed pills

## Background

Live Windows dogfooding (with AhnLab V3 file I/O overhead and post-reload recovery/retention churn) hit `commit compaction audit checkpoint: context deadline exceeded` (`agents-plugin-tool/internal/wsagent/compaction.go:1652-1662`). That failure simultaneously displayed a committed `"압축 · manual · <compaction-checkpoint...>"` audit card and a rolled-back `✗ 컨텍스트 압축 실패` pill (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:488`, `agents-plugin-tool/internal/wsi18n/tables/ko.json:171,442`), alongside an earlier reason-less `✗ 컨텍스트 압축 실패` pill.

Verified root causes from source inspection:

1. **Tight 1 s checkpoint timeout (`auditSinkTimeout`):** `finishExternalSessionRotation` passes `context.Background()` (`compaction.go:1654`), but `auditCapture.writeCheckpoint` applies a fixed `auditSinkTimeout = time.Second` (`agents-plugin-tool/internal/wsagent/audit_capture.go:115-117, 309-351`) around `wsauditstore.Store.AppendCheckpoint` (`agents-plugin-tool/internal/wsauditstore/store.go:433-440, 671-684`). The call waits behind `auditCapture`'s FIFO queue (`audit_capture.go:107-114,263`) and `Store.run()`'s single writer goroutine (`store_writer.go:12-74`), where inline `runRetention()` (`store_writer.go:47`, `retention_policy.go:18-26,41+`), `sweep()` (`store_evict.go:242-261`), and V3-inspected Windows file writes can transiently exceed 1 s even after retention time-slicing.
2. **Split-brain ghost checkpoint on timeout:** When `Store.call` returns `ctx.Err()` (`store.go:676-683`), the queued `jobCheckpoint` is not cancelled or removed. `finishExternalSessionRotation` cleanly rolls back the conversation (restores `compactNote`, retires/kills the newly started session at `compaction.go:1655-1656`, skips `c.update`/CompactEnd, and emits `CompactFailed` via `failStartedRotation` at `:1755-1763`), yet moments later `Store.run()` still executes `jobCheckpoint` (`store_writer.go:122-126`), writes the cut envelope, and advances `recordWindow` (`store_writer.go:336-338`) — leaving a ghost checkpoint card in the audit ring for a rolled-back compaction.
3. **No-`Text` `CompactFailed` emitters:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:488` renders `: Text` only when non-empty, but `agents-plugin-tool/internal/wsagent/compaction.go:1286-1287` (non-rotation `sendStandalonePrompt` failure) and `agents-plugin-tool/internal/wsagent/runner_conv_input.go:991-997` (queued `compact` command-input send failure) emit `CompactFailed` without `Text` (writing detail only to `lastErr`), producing blank failure pills.

## Decisions

- **(3876)=a** *(owner confirmed 2026-12-14, noting `"1초 너무 빡빡한 거 같긴 한데요."`)*: Fix all three gaps together in this dedicated bug ticket in parallel with `261214-refactor-wsauditstore-metadata-retention-and-timeslice`:
  1. Relax the compaction checkpoint commit timeout beyond the fixed 1 s `auditSinkTimeout` (using a dedicated generous checkpoint budget plus bounded retry/backoff) while keeping routine non-checkpoint audit appends bounded.
  2. Eliminate the timeout-rollback split-brain so a timed-out checkpoint commit cannot later append a ghost cut envelope or advance `recordWindow` after `finishExternalSessionRotation` rolls back.
  3. Attach `err.Error()` as `Text` on both no-`Text` `CompactFailed` emitters (`compaction.go:1286-1287`, `runner_conv_input.go:991-997`).
- **Rejected:**
  - Relying solely on `261214-refactor-wsauditstore-metadata-retention-and-timeslice` without fixing the checkpoint timeout budget and ghost-cut cancellation (`(3876)` option b).
  - Splitting ghost-cut atomicity into a later ticket (`(3876)` option c).
- **(3925) [technical, auto-confirmed at promotion]** Checkpoint commit budget and retry: `auditCapture.writeCheckpoint` uses a dedicated `auditCheckpointTimeout = 15 * time.Second` overall deadline (routine appends keep `auditSinkTimeout`). Within that one deadline it makes at most 3 `AppendCheckpoint` attempts, retrying only on errors other than `context.Canceled`/`context.DeadlineExceeded`, `wsauditstore.ErrClosed`, and `wsaudit.ErrDuplicateSource` (which still counts as success). It backs off 250 ms, then 500 ms, through a test-injectable wait seam. Each attempt gets the remaining overall deadline rather than a short per-attempt timeout. When the overall deadline expires, the attempt fails without retry, relying on (3926)'s guarantee that a cancelled job never writes.
  - Rejected: short per-attempt timeouts that re-enqueue on timeout. Each retry would lose its FIFO position behind the very `Store.run()` stall that caused the timeout and would multiply queued checkpoint jobs.
  - Uncertainty: the conversation actor still blocks for up to the 15 s budget at the quiescent rotation boundary. That is the intended trade-off of (3876) item 1; the deadline caps the worst case.
- **(3926) [technical, auto-confirmed at promotion]** Timeout-rollback atomicity, scoped to `jobCheckpoint` only. Every other `Store.call` job (`jobSweep`, `jobDelete`, `jobUnloadIdle`, `jobBarrier`/`jobFlushRead`, `jobReadHistory`, `jobApplyScanResult`/`jobScanComplete`) keeps today's run-even-if-caller-left semantics, so no existing side effect (for example the registry gate that queuing a sweep opens) changes. Jobs are values (`queue []job`, `store.go:458`), so the checkpoint job carries a pointer to a shared atomic state word that `AppendCheckpoint` allocates. The word moves from `queued` to exactly one of `running` or `cancelled` by compare-and-swap. On `ctx.Done()`, `Store.call` tries `queued→cancelled`. If that succeeds, it returns `ctx.Err()` and `Store.run()` later skips the job: no cut envelope, no `recordWindow` advance, no reply. If it fails, `run()` already claimed the job, so the caller waits for the job's real `reply` (or `s.done` → `ErrClosed`) and reports the actual outcome. `Store.run()` tries `queued→running` immediately before executing a `jobCheckpoint` and drops it if the swap fails. Graceful shutdown drains every non-cancelled job exactly as today.
  - Rejected: checking `ctx.Err()` inside `Store.run()` before executing. This check-then-act race lets the deadline expire after the check while the write proceeds and the caller has already returned, so ghost cuts remain possible. Also rejected: removing timed-out jobs from the queue, which needs a new indexed queue structure for no extra guarantee.
- **(3927) [announced, auto-confirmed at promotion; mechanism extended by (3929)]** Scope of item 3 covers every `CompactFailed` emitter that lacks `Text`, including `runner_events_process.go:29-30` (`processExitedWithoutRecovery`) and `:316-317` (`stopProcess`), not only the two `err`-bearing sites listed in (3876). Citation: (3876) item 3 exists to remove blank failure pills. The Background's earlier reason-less pill has an unidentified emitter, and this ticket's original Phase 1 item 3 was titled "Attach error text to all `CompactFailed` emitters", so the symptom is fixed only if no Text-less emitter remains. `stopProcess` derives `Text` from its `reason` argument, with a fixed English fallback when `reason` is empty. `processExitedWithoutRecovery` uses fixed English text stating the agent process exited during compaction.
- **(3929) [technical, auto-confirmed at promotion; from design review]** Guarantee non-empty `CompactFailed` `Text` in two layers. First, keep the specific per-site text from (3876) item 3 and (3927), and make `pirpc_mapper.go:655-666` carry `ev.ErrorMessage` into `Text` when present. Second, normalize once at the single conversation-side boundary where `KindCompact`/`CompactFailed` events reach the ring. That boundary is `applyMode` (`runner_conv_state.go:569-587`), which both `c.apply` and `c.applyCoalesced` call (`runner_events.go:123-128`). Not `c.apply` alone: `LiveCoalescesTurnEnd` events skip it. Also apply the same fallback wherever `c.compactEvent` records the event, if it does not route through `applyMode`. Fill empty `Text` with a fixed English fallback ("compaction failed without a reported reason"). That covers mapper and turn-end paths whose source text can be empty: `codex_mapper.go:706-709` (`end.TurnError`), `runner_events.go:620-632` (`turnErr` on the `TurnAborted` / `!CommandEndConfirms` branches), and `claude_events.go:64` (`l.CompactError`).
  - Rejected: enumerating emitters only. A future emitter could reintroduce blank pills, and the four-site test would still pass.
- **Compatibility Tier:** **T0 transparent** (`wsagent` internal checkpoint timeout/rollback/ring text and `wsauditstore` internal queued-job cancellation check; `CompactFailed` ring `Text` is already rendered by `dashboard.tmpl:488`; no MCP tool, `/mcp` hello, or on-disk format change).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/release-compatibility.md` before editing `agents-plugin-tool/internal/`.
- Preserve bounded non-checkpoint audit sink behavior (`auditSinkTimeout`), idempotent `auditCapture.Recover` / duplicate-identity dedup (`store_writer.go:299-307`, `audit_capture.go:274-278,344-346`), and graceful shutdown queue draining (`store.go:688-698`, `store_writer.go:61-72`).
- Verify with deterministic concurrency/channel-barrier tests (zero real-time `time.Sleep`, per `ai-docs/manuals/testing.md`) proving that a timed-out `AppendCheckpoint` job is skipped by `Store.run()`, writes zero cut envelope, and does not advance `recordWindow`.
- Run `go test -race` on `w5090` (never routine local Windows `go test`) across `./internal/wsauditstore/...` and `./internal/wsagent/...`.
- Merge overlap: `ready/` `261214-bug-compaction-badge-split-after-slow-rotation` edits the same `finishExternalSessionRotation` block (`compaction.go:1644-1663`, refreshing `cut.At` before `commitAuditCheckpoint`). Rebase onto whichever lands first, keeping both changes. With the 15 s budget, `CompactEnd`/`RingCompact` can trail `cut.At` by more than the frontend `AU_COMPACT_POST_SKEW_MS` (10 s), so badge pairing under a slow checkpoint relies on that ticket's frontend relaxation, not on backend timestamp alignment.

## Prior Decisions

- 261214-bug-compaction-hard-cap-latch-and-post-cap-drain (2026-12-14, commit): "Alternative rejected: clearing compactUsageFresh on failure/abort exits, which would discard valid telemetry and break callers observing current usage." — bearing: constrains
- 261213-feat-compaction-medium-lever-and-transcript-search (2026-12-14, commit): "fix(compact): read and flatten the External rotation's full audit window off the actor; incidental stops keep a retired summary" — bearing: supports
- 261208-feat-audit-compaction-window-retention-and-compaction-tool-outputs (2026-12-08, commit): "One index write per landed cut, none per ordinary event; failed index persistence logs without making an already committed checkpoint retryable." — bearing: constrains
- d778c68542 (2026-11-25, commit): "The lead confirmed no stored shape change. The checkpoint and resume intent are still transient until prompt delivery. A durable pending handoff needs a separate approved design." — bearing: constrains
- 261122-feat-ws-builtin-agent-harness (2026-11-24, Result (e11f29bb4)): "Failed checkpoints preserve the previous input and emit no cut." — bearing: supports
- e81c6398ae (2026-11-24, commit): "Use the current audit event shape with a stable source watermark. The worker checkpoint is private and the audit cut is an existing event kind, preserving T0 for the shared audit format." — bearing: constrains
- 261119-feat-ws-audit-capture-harness-adapters (2026-11-24, commit): "Dashboard UI and i18n: exposed additive T0 auditSummary.Estimated (omitempty), paired launch_* subagent rows alongside task_* in dashboard-audit-rows.js" — bearing: supports
- 338a3c2858 (2026-11-23, commit): "Drain the capture before releasing the writer lease so an immediate successor does not race queued events. The later durable checkpoint cut still needs replay identity." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsagent/audit_capture.go`, `agents-plugin-tool/internal/wsagent/compaction.go`, `agents-plugin-tool/internal/wsagent/runner_conv_input.go`, `agents-plugin-tool/internal/wsagent/runner_events_process.go`, `agents-plugin-tool/internal/wsagent/pirpc_mapper.go`, plus the ring-boundary fallback (per (3929)) in `agents-plugin-tool/internal/wsagent/`, `agents-plugin-tool/internal/wsauditstore/store.go`, `agents-plugin-tool/internal/wsauditstore/store_writer.go` |
| scope.surface | cross-module | `wsauditstore.Store.AppendCheckpoint` implementing `wsaudit.CheckpointSink` (`agents-plugin-tool/internal/wsaudit/source.go#L119-L121`, `agents-plugin-tool/internal/wsauditstore/store.go#L433-L440`) called from `wsagent` (`audit_capture.go#L338`, `werk_loop.go#L448`) |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none (`wsaudit.CheckpointSink.AppendCheckpoint` signature and `wslive.Event` `KindCompact` / `CompactFailed` fields are unchanged) |
| scope.test_surface | existing | `agents-plugin-tool/internal/wsagent/audit_capture_test.go`, `agents-plugin-tool/internal/wsagent/compaction_test.go`, `agents-plugin-tool/internal/wsagent/ws_managed_compaction_test.go`, `agents-plugin-tool/internal/wsauditstore/store_test.go`, `agents-plugin-tool/internal/wsauditstore/window_failure_test.go` |
| complexity.reuse_points | confirmed | reuses `wsaudit.ErrDuplicateSource` dedup (`audit_capture.go#L344-L346`, `store_writer.go#L299-L307`), `auditCapture.commitCheckpoint` / `writeCheckpoint` (`audit_capture.go#L309-L351`), `Store.call` (`store.go#L671-L684`), and `Store.run` (`store_writer.go#L12-L74`) |
| complexity.side_effect_risk | moderate | alters checkpoint timeout/retry and queued `jobCheckpoint` cancellation across `auditCapture` and `wsauditstore.Store.run` while preserving shutdown draining and `ErrDuplicateSource` dedup |
| risk.correctness | moderate | race between caller `ctx.Done()` return in `Store.call` and `Store.run` executing `jobCheckpoint` could write a ghost cut or drop a valid retry without atomic job cancellation |
| risk.fit | low | fits existing `auditCapture` checkpoint channel, `Store.call` context handling, and `wslive.CompactFailed` `Text` rendering in `dashboard.tmpl#L488` |
| risk.test | moderate | requires deterministic channel-barrier concurrency tests (no `time.Sleep`) across `wsauditstore` writer stalls and `wsagent` checkpoint retry / `CompactFailed` paths |
| risk.security_or_contract | low | T0 internal timeout/cancellation and failure-pill `Text` changes with no auth, MCP tool, `/mcp` hello, or on-disk schema change |

## Phases

### Phase 1: Fix checkpoint commit budget/retry, cancel timed-out checkpoint jobs before write, and attach CompactFailed error text

1. **Checkpoint commit timeout budget and bounded retry (`agents-plugin-tool/internal/wsagent/audit_capture.go`, `compaction.go`):**
   - Decouple compaction checkpoint commit timing in `auditCapture.writeCheckpoint` (`audit_capture.go:115-117, 309-351`) from the fixed 1 s `auditSinkTimeout` while keeping routine non-checkpoint audit appends bounded under `auditSinkTimeout`.
   - Per (3925): add a dedicated 15 s overall checkpoint deadline with at most 3 attempts on non-context, non-closed, non-duplicate errors and 250 ms / 500 ms backoff through an injectable wait seam. Keep `wsaudit.ErrDuplicateSource` as success (`store_writer.go:299-307`, `audit_capture.go:274-278,344-346`) so a retry after an uncertain write stays idempotent.
2. **Timeout-rollback atomicity / prevent ghost cut envelopes (`agents-plugin-tool/internal/wsauditstore/store.go`, `store_writer.go`):**
   - Ensure that once `AppendCheckpoint` / `Store.call` times out and returns `ctx.Err()` (`store.go:676-683`) so `finishExternalSessionRotation` rolls back (`compaction.go:1652-1662, 1755-1763`), the queued `jobCheckpoint` cannot later execute in `Store.run()` (`store_writer.go:122-126`), write a cut envelope, or advance `recordWindow` (`store_writer.go:336-338`).
   - Preserve graceful shutdown queue draining (`store.go:688-698`, `store_writer.go:61-72`) and idempotent recovery/dedup invariants.
   - Per (3926): give `jobCheckpoint` only a shared pointer to an atomic `queued→running|cancelled` compare-and-swap state. On `ctx.Done()`, `Store.call` cancels a stateful job only if it is still queued; otherwise it waits for the real reply. `Store.run()` claims a `jobCheckpoint` before executing it and skips it if cancelled. Jobs without the state word keep current behavior.
3. **Attach error text to all `CompactFailed` emitters (`agents-plugin-tool/internal/wsagent/compaction.go:1286-1287`, `runner_conv_input.go:991-997`, `runner_events_process.go:29-30,316-317`):**
   - Populate `Text: err.Error()` on both `err`-bearing no-`Text` `CompactFailed` emission sites: `compaction.go:1286-1287` for `sendStandalonePrompt` failure and `runner_conv_input.go:991-997` for queued `compact` command-input send failure.
   - Per (3929), propagate `ev.ErrorMessage` in `pirpc_mapper.go:655-666`, and add the one-place empty-`Text` fallback in `applyMode` (`runner_conv_state.go:569-587`), covering both `c.apply` and `c.applyCoalesced`. That covers `codex_mapper.go:706-709`, `runner_events.go:620-632`, and `claude_events.go:64`.
   - Per (3927), also populate `Text` on the process-end emitters in `agents-plugin-tool/internal/wsagent/runner_events_process.go`. `stopProcess` (`:316-317`) uses its `reason`, with a fixed English fallback. `processExitedWithoutRecovery` (`:29-30`) uses fixed English text saying the agent process exited during compaction. After these edits, `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:488` never renders a blank failure pill.
4. **Verification (on `w5090`):**
   - Add deterministic concurrency/channel-barrier tests (zero `time.Sleep`) verifying:
     - A timed-out `AppendCheckpoint` job is skipped by `Store.run()`, appends zero cut envelope, and leaves `recordWindow` unchanged, while non-timed-out shutdown queue draining still completes normally.
     - Checkpoint commit retry/budget behavior handles transient writer stalls without violating bounded non-checkpoint appends or duplicate-identity dedup.
     - All four `CompactFailed` emission paths (`compaction.go:1286-1287`, `runner_conv_input.go:991-997`, `runner_events_process.go:29-30,316-317`) include their specific non-empty `Text`. A mapper or turn-end `CompactFailed` with empty source text (pirpc without `ErrorMessage`, codex/runner empty turn error, claude empty `CompactError`) reaches the ring with the fallback `Text`. A pirpc `ErrorMessage` is propagated.
     - Non-checkpoint `Store.call` jobs whose caller timed out still run (unchanged semantics).
     - A `Store.call` whose deadline expires after `Store.run()` claimed the job returns the job's real result, not `ctx.Err()`.
   - Run `go vet ./internal/wsauditstore/... ./internal/wsagent/...` and `go test -race ./internal/wsauditstore/... ./internal/wsagent/...` on `w5090`.

### Result (c49f587c01) - 2026-12-14

Landed in three commits (`df2bfc1217..c49f587c01`):

- `ffddbd9b39` **(3926), wsauditstore:** `AppendCheckpoint` gives its `jobCheckpoint` a shared `*atomic.Int32` (`queued→running|cancelled`). On `ctx.Done()`, `Store.call` cancels the job only while it is still queued. Otherwise it waits for the real reply; `replyOrClosed` prefers a reply buffered before `s.done`. `Store.handle` claims a checkpoint before running it and drops a cancelled one: no cut envelope, no `recordWindow` advance, no finalize, no reply. Other job kinds have no state word and behave as before. An already-expired ctx fails fast before enqueue. `appendReady` never runs a checkpoint (it stops at non-append/finalize jobs). New tests in `checkpoint_cancel_test.go` use two unexported `Options` seams that are nil in production (`checkpointClaimed`, `checkpointWaitAfterClaim`).
- `a849149fae` **(3925), wsagent `audit_capture.go`:** `writeCheckpoint` uses one `auditCheckpointTimeout = 15s` deadline across at most 3 attempts. Backoffs are 250 ms and 500 ms through the `auditCheckpointBackoff` seam. There is no retry on `context.Canceled`/`DeadlineExceeded` or `wsauditstore.ErrClosed`. `ErrDuplicateSource` counts as success without advancing `nextSeq`. A deadline that expires during backoff aborts with the context error. Routine appends keep `auditSinkTimeout`. Tests: `audit_checkpoint_retry_test.go`.
- `c49f587c01` **(3876-3, 3927, 3929), CompactFailed `Text`:** `err.Error()` at `compaction.go` (sendStandalonePrompt) and `runner_conv_input.go` (queued compact send). Fixed English text at `processExitedWithoutRecovery`, and at `stopProcess` (the `reason` is appended when non-empty). pirpc `handleCompactionEnd` carries the trimmed `ErrorMessage`. `applyMode` (shared by `apply` and `applyCoalesced`) fills an empty or whitespace-only CompactFailed `Text` with `compactFailedFallbackText` ("compaction failed without a reported reason"). `compactEvent` only updates state and never writes the ring, so it needs no fallback. Tests: `compact_failed_text_test.go`.

Verification (local macOS adaptive `exec.locked`; the lead overrode the `w5090` profile):
- `go vet ./internal/wsauditstore/... ./internal/wsagent/...`: pass, 0 warnings. Leaves also ran `GOOS=windows go vet` on both packages: pass.
- `go test -race -count=1 ./internal/wsauditstore/...`: ok (69s).
- `go test -race -count=1 ./internal/wsagent/...`: ok twice (426s, 492s). An earlier run overlapped a local daemon restart. It hit the 40m `-timeout` with goroutines parked in `lead_fake_test.go:48` (`newFakeStream`). The hang did not reproduce in either clean rerun, and the hung test name was lost to output truncation.
- Review (lite): `code-review-lite` clean, `code-review-performance:medium` clean.

Forward: a live dogfood repro (lead FYI 2026-12-14) showed a leaf ending its turn with no final message after `commit compaction audit checkpoint: context deadline exceeded` during a daemon restart. That ran on the pre-fix 1 s budget. Resuming the turn after a rolled-back compaction is outside this ticket's contract.
