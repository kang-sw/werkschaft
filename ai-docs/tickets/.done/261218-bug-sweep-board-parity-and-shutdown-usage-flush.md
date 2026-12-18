---
title: "즉시 스윕 회귀 수선: 보드 골든·와이어링 정합성 및 우아한 종료 시 Werk 사용량 플러시 보존"
related:
  261216-feat-whiteboard-realtime-inplace-update-and-motion: introduced frame asset changes (SUITE-1) and boardStageInput null-guard refactor (SUITE-2)
  261216-feat-pirpc-openrouter-actual-cost-ledger: introduced shared SourceEventTokenUsage ledger admission (INT-1)
  261216-feat-openrouter-usage-aggregation-and-pricing-catalog: migrated production Werk callback to shared source-event admission (INT-1)
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 49e58863ab5430cf
completed: 2026-12-18
---

# Immediate Sweep Repair: Board Golden/Wiring Parity and Graceful-Shutdown Usage Flush

## Background

Immediate watermark review sweep `21f8288be8d9ff93baa495e639543c52ef799497..cdd7d0bd086a179cf54c8ab25ba75d5009f3a595` (`598b818a-01-findings.md`, integration artifact `01c9c896-01-findings.md`) returned `outcome: fix` with three bounded, in-envelope findings blocking slice closure:

1. **SUITE-1 (Critical) — `TestBoardJSONGoldenParity` stale golden**: `a32c6bb969ca` updated whiteboard frame inputs (`doc-frame.js`, `page-sticky.css`, `page-stream.css`), deterministically rotating the framed-document content-hash filenames embedded in rendered iframe HTML (`wswhiteboard/render.go` `newFrameFile`), without regenerating `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json`. Evidence: `agents-plugin-tool/internal/wswhiteboard/render.go#L394-L397`; `git diff a32c6bb969ca^1 a32c6bb969ca -- agents-plugin-tool/internal/wswhiteboard/assets/{doc-frame.js,page-sticky.css,page-stream.css}`.
2. **SUITE-2 (Critical) — `TestBoardKeepWiring` stale static assertion**: `7e8b2eae37` (merged in `a32c6bb969ca`) changed `dashboard-board.js` from `html = boardStageInput(boardLatest.html || html);` to `var staged = boardStageInput(boardLatest.html || html);` with explicit `staged === null && typeof html === "string"` pending preservation before `html = staged;`, without updating the static order check in `internal/wsdashboard/board_keep_test.go`. Evidence: `agents-plugin-tool/internal/wsdashboard/board_keep_test.go#L11-L40` and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board.js#L121-L130`.
3. **INT-1 (Important) — Late Werk/Pi source-event usage dropped during graceful daemon shutdown**: `cdd7d0bd086a` removed the legacy production `RecordWerkUsage` callback (`cmd/ws-mcp/dashboard.go`) in favor of `SourceEventTokenUsage` routed through `Daemon.RecordHarnessTokenUsage` -> `recordTokenUsage` -> `recordPiTokenUsage`. However, `Daemon.Close` (`internal/wsdashboard/daemon_runtime.go:461-475`) calls `d.planUsage.beginClose()` (setting `s.closed = true`) and `d.planUsage.waitClose(ctx)` before `d.agents.Close()` drains active agents/conversations, and afterwards flushes only legacy `flushWerkUsage`. Because `usage_cost_ingest.go` drops events when `s.closed` is true and no post-drain `flushTokenUsage` runs, live Werk/Pi responses completing during graceful shutdown are lost from both the shared cost ledger and derived Werk compatibility aggregates. Evidence: `agents-plugin-tool/internal/wsdashboard/usage_cost_ingest.go#L427-L452`, `agents-plugin-tool/internal/wsdashboard/plan_usage.go#L568-L608`, and `agents-plugin-tool/internal/wsdashboard/daemon_runtime.go#L510-L582`.

## Decisions

All choices below are settled under standing Owner directive `pref.low-risk-autonomy-ci-soak-and-sweeps` and `/lead-review` `### Immediate sweep` autonomous bounded in-envelope repair authority (zero user-facing product changes or T3 surface changes).

1. **Compatibility tier: T0 transparent (0.55.x, schema 1 unchanged).**
   - `SUITE-1` and `SUITE-2` touch test fixtures and test assertions only.
   - `INT-1` changes only in-process `wsdashboard` shutdown state/flush ordering; SQLite `wsmeta` schema 1, table columns, MCP wire payloads, and `wsmeta.FlushHarnessTokenUsage` transactional event-ID deduplication (`internal/wsmeta/harness_usage.go`, `internal/wsmeta/werk_usage.go`) are unchanged. Both versions read and write the same schema-1 rows. Reopening after either version uses the same readers, with no migration or unknown fields to recover (`agents-plugin-tool/internal/wsmeta/store.go:41-43,243-252,540-576,609-721`, `harness_usage.go:145-249`, `harness_usage_daily.go:116`, `werk_usage_daily.go:123`).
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

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/)

- Strict adherence to `rule.unified-test-wait-criteria`: no new `time.Sleep`, `time.After`, raw timers/tickers, or non-browser `context.WithTimeout` in new/modified tests; `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` must pass with 0 baseline additions.
- Production whiteboard/dashboard JS files (`dashboard-board.js`, `dashboard-board-staging.js`, `wswhiteboard/assets/*`) are NOT modified by this ticket.
- Out of scope: `FLAKE-1` (`internal/wsagent/whiteboard_only_test.go:331` rerun-only failure — tracked separately as a minor review follow-up).

## Prior Decisions

- 261216-feat-openrouter-usage-aggregation-and-pricing-catalog (2026-12-18, commit): "T0 / schema 1 compatibility on 0.55.x." — bearing: constrains
- c0d75771e89a (2026-12-17, commit): "route source-event admission through resolved registration lifecycle instead of comparing harness labels to the Pi column or concrete *pirpcProcess type" — bearing: constrains
- 261216-feat-whiteboard-realtime-inplace-update-and-motion (2026-12-17, commit): "Integration owns test fixture migration, generated parity, browser and composite gates. No generated bundles or motion changes." — bearing: supports
- aef072b1a08c (2026-12-17, commit): "Pi ingest refuses after close and counts in-flight held lookups through probes while holding mu, with Done after staging so waitClose drains the pending event transactionally." — bearing: constrains. Decision 4 moves the refusal boundary to sealing and preserves the pre-close lookup join before the final flush.
- ebc7c34ad40a (2026-12-17, commit): "Regenerated via WS_UPDATE_BOARD_JSON_GOLDEN=1 go test -count=1 -run '^TestBoardJSONGoldenParity$' ./internal/wsdashboard from agents-plugin-tool" — bearing: supports
- aa9fb93106a9 (2026-12-01, commit): "An always-running catalog loop cannot join the one-shot probe WaitGroup: existing callers wait for probes without closing the daemon." — bearing: constrains
- 261127-feat-ws-werk-usage-metrics-and-openai-codex-unification (2026-11-28, commit): "30s debounce + shutdown flush" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names the golden fixture, board_keep_test.go and five shutdown/usage Go files |
| scope.surface | internal | Existing Daemon.RecordHarnessTokenUsage entry point; changes stay inside wsdashboard shutdown/admission and tests |
| scope.new_public_symbol | no | Proposed finishClose and sealed are unexported; no new exported entry point |
| scope.new_type_contract | no | Existing HarnessTokenUsageDelta and wsmeta flush signatures retained; sealed is private lifecycle state |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/{board_keep_test.go,board_json_golden_test.go,usage_cost_ingest_test.go,daemon_shutdown_order_test.go} |
| complexity.reuse_points | confirmed | usage_cost_ingest.go#L369-L403 deferred/verified staging; plan_usage_token_matrix.go#L369-L374 and plan_usage_werk.go#L341-L346 already serialize flushes |
| complexity.side_effect_risk | high | Admission, probe waiting, timer shutdown and SQLite close ordering interact with concurrent producer drain |
| risk.correctness | high | Missing or repeated final admission loses or double-counts durable cost and token aggregates |
| risk.fit | moderate | Reuses existing deferred admission and joint transaction while adding a second lifecycle boundary |
| risk.test | high | Requires causal shutdown ordering plus exact-once SQLite reopen/replay assertions across derived aggregates |
| risk.security_or_contract | moderate | Durable usage accounting and T0 schema-1 reader/writer compatibility must remain intact |

## Phases

### Phase 1: Reconcile board golden/wiring tests and preserve late source-event usage across graceful daemon shutdown

#### Goals
1. **SUITE-1**: Regenerate `agents-plugin-tool/frontend/src/board-json/testdata/golden-steps.json` via `WS_UPDATE_BOARD_JSON_GOLDEN=1 go test -count=1 ./internal/wsdashboard -run TestBoardJSONGoldenParity`, verify the golden diff contains only expected frame asset content-hash updates from `a32c6bb969ca`, and confirm `TestBoardJSONGoldenParity` passes cleanly without the update flag.
2. **SUITE-2**: Update `agents-plugin-tool/internal/wsdashboard/board_keep_test.go` (`TestBoardKeepWiring`) to assert the merged `var staged = boardStageInput(boardLatest.html || html);` + null-pending guard + `html = staged;` sequence before `morphBoard`, and confirm `TestBoardKeepWiring` passes.
3. **INT-1**: Implement the `closed` vs `sealed` two-phase close lifecycle and post-drain `finishClose(ctx)` across `agents-plugin-tool/internal/wsdashboard/{plan_usage.go,usage_cost_ingest.go,plan_usage_token_matrix.go,plan_usage_werk.go,daemon_runtime.go}` so late source-event Werk/Pi usage arriving after `beginClose()` and during producer drain is deferred-staged without starting probes/timers, persisted once by `finishClose` strictly after `teardownWG.Wait()`/`flushWG.Wait()` and before `d.meta.Close()`, and rejected once `sealed` is true.
4. **Deterministic regressions for INT-1**:
   - Store-level shutdown drain regression (real `wsmeta.Open` temp DB): call `beginClose()` (and `waitClose`), deliver a nonzero Werk source-event delta with provider cost and `WerkUsageDetail` during the drain window, verify no probe or flush timer starts, call `finishClose(context.Background())` (and verify a second post-seal event is rejected and a second `finishClose` is idempotent), close `wsmeta`, reopen SQLite with a fresh store, assert exact-once persistence in cost events, harness bucket/daily, session turn, and derived Werk compatibility lifetime/bucket/daily rows, then replay the identical `EventID` on the reopened store + flush and assert zero double-counting.
   - Daemon-level shutdown ordering regression (real `wsmeta` + fake `AgentHost` whose `Close()` emits `Daemon.RecordHarnessTokenUsage` with a nonzero Werk source-event delta during teardown): call `Daemon.Close()`, reopen SQLite, and assert exact-once persistence of the late Werk cost event and compatibility aggregates.

#### Verification

Run Go commands from `agents-plugin-tool/` (the Go module); run the root-relative npm command from the repository root. Evidence: `agents-plugin-tool/go.mod`, `agents-plugin-tool/frontend/package.json`.
- `go test -race -count=1 -run '^(TestBoardJSONGoldenParity|TestBoardKeepWiring|TestUsageCost|TestPlanUsage|TestWerk|TestDaemonClose|TestOpenRouterUsage)' ./internal/wsdashboard` (plus exact new regression test names with `-count=5`).
- `go test -race -count=1 ./internal/wsdashboard` via `ws/exec.locked` and `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`.
- `GOOS=windows go vet ./internal/wsdashboard/... ./cmd/ws-mcp/...` and `git diff --check`.
- `npm run --prefix agents-plugin-tool/frontend verify` (or `node --test agents-plugin-tool/frontend/src/board-json/board-json.test.ts` for the golden consumer).

### Result (87b8f5187a) - 2026-12-18

- SUITE-1 and SUITE-2 landed in `d591806a0c`. Across eight golden steps, only the frame CSS and JS filenames and their derived hashes and references changed. HTML and lengths otherwise matched. The wiring test checks raw snapshot preservation, pending publication and early return before the staged value can reach the board morph. Production assets are unchanged.
- INT-1 landed in `f87902b2f5`. Shutdown stops background work first. Durable source events arriving during agent and ephemeral pool teardown enter the deferred queue without a seen lookup or timer. After both teardown and flush hooks finish, the store seals admission, joins outstanding work, and attempts both serialized flushes before SQLite closes. The existing schema-1 transaction still owns event-ID deduplication (T0).
- The store and daemon regressions exercise a real Werk event, blocked SQLite writer, admission boundaries, exact-once durable rows after reopen and replay, and aggregate, legacy and memory-only paths.
- The focused dashboard race run passed 196 tests and subtests. Five race repetitions of the four new regressions passed all 20 runs. The default package deadline coincided with a `TestEntryRowsStreams` failure. It passed five isolated race runs. With Homebrew Python first on PATH, locked `go test -timeout 40m -race -count=1 ./internal/wsdashboard` passed 7,886 tests and subtests with eight opt-in or fixture skips in 2,108 seconds.
- Both wait and Windows guards passed without baseline additions, as did Windows vet for the dashboard and ws-mcp, `git diff --check`, and the ticket's targeted Node golden consumer (16 passed). Verification emitted zero warnings. Go 1.26.2 ran the checks with the module's Go 1.23.0 language target.
- Full four-lens review covered all nine changed code, fixture and test files in `02a1267d95a7dbc5808427e4352b419c49ae6149..87b8f5187a4d52d89d453641c82dfdcb811b80d3`. No Critical or Important findings or post-review repairs. Fit noted three minor opportunities to reuse the token retry scheduler, clarify skipped lookups in deferred-event comments and share the test write barrier. FLAKE-1 remains separate.
