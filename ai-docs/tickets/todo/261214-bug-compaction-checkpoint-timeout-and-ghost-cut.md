---
title: "컨텍스트 압축 체크포인트 타임아웃·유령 기록 불일치 및 실패 배지 오류 문구 누락 수정"
related:
  261214-refactor-wsauditstore-metadata-retention-and-timeslice: complementary — removes upstream Store.run() retention stall; this ticket fixes checkpoint timeout budget, timeout-rollback atomicity, and missing CompactFailed pill text
---

# Fix compaction checkpoint commit timeout, ghost audit cut on rollback, and no-text CompactFailed pills

## Background

Live Windows dogfooding (with AhnLab V3 file I/O overhead and post-reload recovery/retention churn) hit `commit compaction audit checkpoint: context deadline exceeded` (`agents-plugin-tool/internal/wsagent/compaction.go:1652-1662`). That failure simultaneously displayed a committed `"압축 · manual · <compaction-checkpoint...>"` audit card and a rolled-back `✗ 컨텍스트 압축 실패` pill (`dashboard.tmpl:488`, `internal/wsi18n/tables/ko.json:171,441`), alongside an earlier reason-less `✗ 컨텍스트 압축 실패` pill.

Verified root causes from source inspection:

1. **Tight 1 s checkpoint timeout (`auditSinkTimeout`):** `finishExternalSessionRotation` passes `context.Background()` (`compaction.go:1654`), but `auditCapture.writeCheckpoint` applies a fixed `auditSinkTimeout = time.Second` (`agents-plugin-tool/internal/wsagent/audit_capture.go:115-117, 309-351`) around `wsauditstore.Store.AppendCheckpoint` (`agents-plugin-tool/internal/wsauditstore/store.go:433-440, 671-684`). The call waits behind `auditCapture`'s FIFO queue (`audit_capture.go:107-114,263`) and `Store.run()`'s single writer goroutine (`store_writer.go:12-74`), where inline `runRetention()` (`store_writer.go:47`, `retention_policy.go:18-26,41+`), `sweep()` (`store_evict.go:242-261`), and V3-inspected Windows file writes can transiently exceed 1 s even after retention time-slicing.
2. **Split-brain ghost checkpoint on timeout:** When `Store.call` returns `ctx.Err()` (`store.go:676-683`), the queued `jobCheckpoint` is not cancelled or removed. `finishExternalSessionRotation` cleanly rolls back the conversation (restores `compactNote`, retires/kills the newly started session at `compaction.go:1655-1656`, skips `c.update`/CompactEnd, and emits `CompactFailed` via `failStartedRotation` at `:1755-1763`), yet moments later `Store.run()` still executes `jobCheckpoint` (`store_writer.go:122-126`), writes the cut envelope, and advances `recordWindow` (`store_writer.go:336-338`) — leaving a ghost checkpoint card in the audit ring for a rolled-back compaction.
3. **No-`Text` `CompactFailed` emitters:** `dashboard.tmpl:488` renders `: Text` only when non-empty, but `agents-plugin-tool/internal/wsagent/compaction.go:1286-1287` (non-rotation `sendStandalonePrompt` failure) and `agents-plugin-tool/internal/wsagent/runner_conv_input.go:991-997` (queued `compact` command-input send failure) emit `CompactFailed` without `Text` (writing detail only to `lastErr`), producing blank failure pills.

## Decisions

- **(3876)=a** *(owner confirmed 2026-12-14, noting `"1초 너무 빡빡한 거 같긴 한데요."`)*: Fix all three gaps together in this dedicated bug ticket in parallel with `261214-refactor-wsauditstore-metadata-retention-and-timeslice`:
  1. Relax the compaction checkpoint commit timeout beyond the fixed 1 s `auditSinkTimeout` (using a dedicated generous checkpoint budget plus bounded retry/backoff) while keeping routine non-checkpoint audit appends bounded.
  2. Eliminate the timeout-rollback split-brain so a timed-out checkpoint commit cannot later append a ghost cut envelope or advance `recordWindow` after `finishExternalSessionRotation` rolls back.
  3. Attach `err.Error()` as `Text` on both no-`Text` `CompactFailed` emitters (`compaction.go:1286-1287`, `runner_conv_input.go:991-997`).
- **Rejected:**
  - Relying solely on `261214-refactor-wsauditstore-metadata-retention-and-timeslice` without fixing the checkpoint timeout budget and ghost-cut cancellation (`(3876)` option b).
  - Splitting ghost-cut atomicity into a later ticket (`(3876)` option c).
- **Compatibility Tier:** **T0 transparent** (`wsagent` internal checkpoint timeout/rollback/ring text and `wsauditstore` internal queued-job cancellation check; `CompactFailed` ring `Text` is already rendered by `dashboard.tmpl:488`; no MCP tool, `/mcp` hello, or on-disk format change).

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/release-compatibility.md` before editing `agents-plugin-tool/internal/`.
- Preserve bounded non-checkpoint audit sink behavior (`auditSinkTimeout`), idempotent `auditCapture.Recover` / duplicate-identity dedup (`store_writer.go:299-307`, `audit_capture.go:274-278,344-346`), and graceful shutdown queue draining (`store.go:688-698`, `store_writer.go:61-72`).
- Verify with deterministic concurrency/channel-barrier tests (zero real-time `time.Sleep`, per `ai-docs/manuals/testing.md`) proving that a timed-out `AppendCheckpoint` job is skipped by `Store.run()`, writes zero cut envelope, and does not advance `recordWindow`.
- Run `go test -race` on `w5090` (never routine local Windows `go test`) across `./internal/wsauditstore/...` and `./internal/wsagent/...`.

## Phases

### Phase 1: Fix checkpoint commit budget/retry, cancel timed-out checkpoint jobs before write, and attach CompactFailed error text

1. **Checkpoint commit timeout budget and bounded retry (`agents-plugin-tool/internal/wsagent/audit_capture.go`, `compaction.go`):**
   - Decouple compaction checkpoint commit timing in `auditCapture.writeCheckpoint` (`audit_capture.go:115-117, 309-351`) from the fixed 1 s `auditSinkTimeout` while keeping routine non-checkpoint audit appends bounded under `auditSinkTimeout`.
   - *Suggested approach (to settle at `ready/` promotion):* use a dedicated 10–15 s checkpoint commit timeout plus bounded retry/backoff on transient timeout, relying on duplicate-identity dedup (`store_writer.go:299-307`, `audit_capture.go:274-278,344-346`) if a retry follows an uncertain boundary.
2. **Timeout-rollback atomicity / prevent ghost cut envelopes (`agents-plugin-tool/internal/wsauditstore/store.go`, `store_writer.go`):**
   - Ensure that once `AppendCheckpoint` / `Store.call` times out and returns `ctx.Err()` (`store.go:676-683`) so `finishExternalSessionRotation` rolls back (`compaction.go:1652-1662, 1755-1763`), the queued `jobCheckpoint` cannot later execute in `Store.run()` (`store_writer.go:122-126`), write a cut envelope, or advance `recordWindow` (`store_writer.go:336-338`).
   - Preserve graceful shutdown queue draining (`store.go:688-698`, `store_writer.go:61-72`) and idempotent recovery/dedup invariants.
   - *Suggested approach (to settle at `ready/` promotion):* perform an atomic job-context cancellation check inside `Store.run()` immediately before executing `jobCheckpoint`, paired with cancelling that job context before `Store.call` returns on caller timeout / rollback.
3. **Attach error text to all `CompactFailed` emitters (`agents-plugin-tool/internal/wsagent/compaction.go:1286-1287`, `runner_conv_input.go:991-997`):**
   - Populate `Text: err.Error()` on both no-`Text` `CompactFailed` emission sites (`compaction.go:1286-1287` for `sendStandalonePrompt` failure and `runner_conv_input.go:991-997` for queued `compact` command-input send failure) so `dashboard.tmpl:488` displays the failure reason instead of a blank pill.
4. **Verification (on `w5090`):**
   - Add deterministic concurrency/channel-barrier tests (zero `time.Sleep`) verifying:
     - A timed-out `AppendCheckpoint` job is skipped by `Store.run()`, appends zero cut envelope, and leaves `recordWindow` unchanged, while non-timed-out shutdown queue draining still completes normally.
     - Checkpoint commit retry/budget behavior handles transient writer stalls without violating bounded non-checkpoint appends or duplicate-identity dedup.
     - Both `CompactFailed` emission paths (`compaction.go:1286-1287`, `runner_conv_input.go:991-997`) include non-empty error `Text`.
   - Run `go vet ./internal/wsauditstore/... ./internal/wsagent/...` and `go test -race ./internal/wsauditstore/... ./internal/wsagent/...` on `w5090`.
