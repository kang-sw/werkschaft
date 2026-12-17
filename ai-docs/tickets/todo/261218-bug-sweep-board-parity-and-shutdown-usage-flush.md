---
title: "즉시 스윕 회귀 수선: 보드 골든·와이어링 정합성 및 우아한 종료 시 Werk 사용량 플러시 보존"
related:
  261216-feat-whiteboard-realtime-inplace-update-and-motion: introduced frame asset changes (SUITE-1) and boardStageInput null-guard refactor (SUITE-2)
  261216-feat-pirpc-openrouter-actual-cost-ledger: introduced shared SourceEventTokenUsage ledger admission (INT-1)
  261216-feat-openrouter-usage-aggregation-and-pricing-catalog: migrated production Werk callback to shared source-event admission (INT-1)
---

# Immediate Sweep Repair: Board Golden/Wiring Parity and Graceful-Shutdown Usage Flush

## Background

Immediate watermark review sweep `21f8288be8d9ff93baa495e639543c52ef799497..cdd7d0bd086a179cf54c8ab25ba75d5009f3a595` (`598b818a-01-findings.md`, integration artifact `01c9c896-01-findings.md`) returned `outcome: fix` with three bounded, in-envelope findings blocking slice closure:

1. **SUITE-1 (Critical) — `TestBoardJSONGoldenParity` stale golden**: `a32c6bb969ca` updated whiteboard frame inputs (`doc-frame.js`, `page-sticky.css`, `page-stream.css`), deterministically rotating the framed-document content-hash filenames embedded in rendered iframe HTML (`wswhiteboard/render.go` `newFrameFile`), without regenerating `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json`.
2. **SUITE-2 (Critical) — `TestBoardKeepWiring` stale static assertion**: `7e8b2eae37` (merged in `a32c6bb969ca`) changed `dashboard-board.js` from `html = boardStageInput(boardLatest.html || html);` to `var staged = boardStageInput(boardLatest.html || html);` with explicit `staged === null && typeof html === "string"` pending preservation before `html = staged;`, without updating the static order check in `internal/wsdashboard/board_keep_test.go`.
3. **INT-1 (Important) — Late Werk/Pi source-event usage dropped during graceful daemon shutdown**: `cdd7d0bd086a` removed the legacy production `RecordWerkUsage` callback (`cmd/ws-mcp/dashboard.go`) in favor of `SourceEventTokenUsage` routed through `Daemon.RecordHarnessTokenUsage` -> `recordTokenUsage` -> `recordPiTokenUsage`. However, `Daemon.Close` (`internal/wsdashboard/daemon_runtime.go`) calls `d.planUsage.beginClose()` (setting `s.closed = true`) and `d.planUsage.waitClose(ctx)` before `d.agents.Close()` drains active agents/conversations, and afterwards flushes only legacy `flushWerkUsage`. Because `usage_cost_ingest.go` drops events when `s.closed` is true and no post-drain `flushTokenUsage` runs, live Werk/Pi responses completing during graceful shutdown are lost from both the shared cost ledger and derived Werk compatibility aggregates.

## Decisions

All choices below are settled under standing Owner directive `pref.low-risk-autonomy-ci-soak-and-sweeps` and `/lead-review` `### Immediate sweep` autonomous bounded in-envelope repair authority (zero user-facing product changes or T3 surface changes).

1. **Compatibility tier: T0 transparent (0.55.x, schema 1 unchanged).**
   - `SUITE-1` and `SUITE-2` touch test fixtures and test assertions only.
   - `INT-1` changes only in-process `wsdashboard` shutdown state/flush ordering; SQLite `wsmeta` schema 1, table columns, MCP wire payloads, and `wsmeta.FlushHarnessTokenUsage` transactional event-ID deduplication (`internal/wsmeta/harness_usage.go`, `internal/wsmeta/werk_usage.go`) are unchanged. Old and new binaries read and write identical on-disk shapes.
2. **`SUITE-1`: Regenerate `golden-steps.json` after confirming cache-busting-only diff.**
   - Regenerate `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` via `TestBoardJSONGoldenParity`'s golden update flag (`WS_UPDATE_BOARD_JSON_GOLDEN=1`) and inspect the diff to confirm only the intended frame content-hash filenames (`wb-frame-*.{css,js}`) and derived hashes/lengths/revs changed (zero unintended DOM/markup regressions).
   - *Rejected:* weakening `TestBoardJSONGoldenParity` or stripping frame asset names from golden output (would mask real whiteboard frame-asset drift).
3. **`SUITE-2`: Reconcile `TestBoardKeepWiring` with the null-safe `staged` control flow without editing production JS.**
   - Update `agents-plugin-tool/internal/wsdashboard/board_keep_test.go` to check `var staged = boardStageInput(boardLatest.html || html);`, the null-pending preservation branch (`staged === null && typeof html === "string"` preserving `boardLatest.raw` and recording pending before returning), and `html = staged;` strictly before `morphBoard(el, html, boardPrev)` while preserving all existing downstream checks (`boardRecordPending()`, `boardPendingBadge()`, `boardHoldIndicators()`, `kept.h.apply()`, and finalizers).
   - *Rejected:* reverting `dashboard-board.js` to `html = boardStageInput(...)` (would reintroduce the null-overwrite defect fixed in `7e8b2eae37`) or deleting the wiring test.
4. **`INT-1`: Two-phase `closed` / `sealed` shutdown lifecycle + post-drain final joint flush in `wsdashboard`.**
   - Separate stopping background activity (`closed = true`, set by `beginClose()`: stops werk/token flush timers, cancels `lifetimeCtx`, prevents new background probes) from sealing usage admission (`sealed = true`, set only by a new `finishClose(ctx)` after producers drain).
   - Guard usage admission against `s.sealed` (not `s.closed`) in `recordPiTokenUsage`, `recordTokenUsage`, and `recordWerkUsage`:
     - In `recordPiTokenUsage` (`internal/wsdashboard/usage_cost_ingest.go`), drop only when `s.sealed || s.costDuplicateLocked(id)`.
     - While draining (`s.closed && !s.sealed`): when `meta != nil`, skip `s.probes.Add(1)` and skip `meta.HarnessCostSeen(...)` and directly enqueue via `stageDeferredPiCostEventLocked(ev, id)` (no optimistic RAM mutation, no new probe goroutine, no flush timer since `scheduleTokenFlushLocked` is a no-op under `s.closed`). Memory-only stores (`meta == nil`) continue using `stageVerifiedPiCostEventLocked` without scheduling timers/probes.
     - Aggregate-mode deltas in `recordTokenUsage` and legacy `recordWerkUsage` continue staging into their pending maps without scheduling timers while `s.closed && !s.sealed`, and return early once `s.sealed` is true.
   - `planUsageStore.waitClose(ctx)` waits for pre-close probes and `pricingDone` to exit without marking usage sealed; do not leave late drain events unflushed.
   - New `planUsageStore.finishClose(ctx)`: sets `sealed = true` under `mu` (idempotent), ensures pre-close probes/pricing waits have finished, and runs one authoritative final flush of both `flushTokenUsage(ctx)` (joint harness/cost ledger + derived Werk compatibility rows via `wsmeta.FlushHarnessTokenUsage` with atomic `AcceptedCostIDs` dedup) and `flushWerkUsage(ctx)` (legacy compatibility maps), serialized by `usageFlushMu`.
   - `planUsageStore.close(ctx)` calls `beginClose()`, `waitClose(ctx)`, and `finishClose(ctx)` so standalone store callers continue to flush completely.
   - `Daemon.Close` (`internal/wsdashboard/daemon_runtime.go`) keeps `d.planUsage.beginClose()` and `d.planUsage.waitClose(ctx)` before `teardownWG`, and replaces the legacy-only `flushWerkUsage(context.Background())` call after `teardownWG.Wait()` / `flushWG.Wait()` (and strictly before `d.meta.Close()`) with `d.planUsage.finishClose(context.Background())`.
   - *Rejected:* (a) deferring `beginClose()` until after `agents.Close()` (keeps background timers/probes and `lifetimeCtx` live during HTTP/agent teardown); (b) restoring the removed production `RecordWerkUsage` callback in `cmd/ws-mcp/dashboard.go` (reintroduces dual-path Werk accounting retired by `cdd7d0bd086a`); (c) running `HarnessCostSeen` / `probes.Add(1)` during drain after `waitClose` (races `probes.Wait()` and risks blocking drain on SQLite reads).

## Constraints

- Applicable implementation convention manuals:
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- Strict adherence to `rule.unified-test-wait-criteria`: no new `time.Sleep`, `time.After`, raw timers/tickers, or non-browser `context.WithTimeout` in new/modified tests; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass with 0 baseline additions.
- Production whiteboard/dashboard JS files (`dashboard-board.js`, `dashboard-board-staging.js`, `wswhiteboard/assets/*`) are NOT modified by this ticket.
- Out of scope: `FLAKE-1` (`internal/wsagent/whiteboard_only_test.go:331` rerun-only failure — tracked separately as a minor review follow-up).

## Phases

### Phase 1: Reconcile board golden/wiring tests and preserve late source-event usage across graceful daemon shutdown

#### Goals
1. **SUITE-1**: Regenerate `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` via `WS_UPDATE_BOARD_JSON_GOLDEN=1 go test ./internal/wsdashboard -run TestBoardJSONGoldenParity`, verify the golden diff contains only expected frame asset content-hash updates from `a32c6bb969ca`, and confirm `TestBoardJSONGoldenParity` passes cleanly without the update flag.
2. **SUITE-2**: Update `agents-plugin-tool/internal/wsdashboard/board_keep_test.go` (`TestBoardKeepWiring`) to assert the merged `var staged = boardStageInput(boardLatest.html || html);` + null-pending guard + `html = staged;` sequence before `morphBoard`, and confirm `TestBoardKeepWiring` passes.
3. **INT-1**: Implement the `closed` vs `sealed` two-phase close lifecycle and post-drain `finishClose(ctx)` across `agents-plugin-tool/internal/wsdashboard/{plan_usage.go,usage_cost_ingest.go,plan_usage_token_matrix.go,plan_usage_werk.go,daemon_runtime.go}` so late source-event Werk/Pi usage arriving after `beginClose()` and during producer drain is deferred-staged without starting probes/timers, persisted once by `finishClose` strictly after `teardownWG.Wait()`/`flushWG.Wait()` and before `d.meta.Close()`, and rejected once `sealed` is true.
4. **Deterministic regressions for INT-1**:
   - Store-level shutdown drain regression (real `wsmeta.Open` temp DB): call `beginClose()` (and `waitClose`), deliver a nonzero Werk source-event delta with provider cost and `WerkUsageDetail` during the drain window, verify no probe or flush timer starts, call `finishClose(context.Background())` (and verify a second post-seal event is rejected and a second `finishClose` is idempotent), close `wsmeta`, reopen SQLite with a fresh store, assert exact-once persistence in cost events, harness bucket/daily, session turn, and derived Werk compatibility lifetime/bucket/daily rows, then replay the identical `EventID` on the reopened store + flush and assert zero double-counting.
   - Daemon-level shutdown ordering regression (real `wsmeta` + fake `AgentHost` whose `Close()` emits `Daemon.RecordHarnessTokenUsage` with a nonzero Werk source-event delta during teardown): call `Daemon.Close()`, reopen SQLite, and assert exact-once persistence of the late Werk cost event and compatibility aggregates.

#### Verification
- `go test -race -count=1 -run '^(TestBoardJSONGoldenParity|TestBoardKeepWiring|TestUsageCost|TestPlanUsage|TestWerk|TestDaemonClose|TestOpenRouterUsage)' ./internal/wsdashboard` (plus exact new regression test names with `-count=5`).
- `go test -race -count=1 ./internal/wsdashboard` (or focused full package `-race` via `ws/exec.locked`) and `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`.
- `GOOS=windows go vet ./internal/wsdashboard/... ./cmd/ws-mcp/...` and `git diff --check`.
- `npm run --prefix agents-plugin-tool/frontend verify` (or board-json parity tests consuming `golden-steps.json` to confirm TS/Node golden consumers also pass cleanly!).
