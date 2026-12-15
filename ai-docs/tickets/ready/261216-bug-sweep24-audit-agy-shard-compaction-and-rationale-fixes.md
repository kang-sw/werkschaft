---
title: 스윕 24 감사·AGY 샤드·컴팩션 폴드·근거 조회 결함 및 회귀 테스트 수선
related:
  261215-feat-filter-unreadable-thinking-and-noop-hook-audit-rows: S24-C1 audit_display harness-name gate
  261214-feat-agy-acp-single-process-multiplexer: S24-C2, S24-I1, S24-I3, S24-I4, S24-I7 AGY shard lifecycle and backpressure
  261215-feat-compaction-balanced-sequential-folding: S24-I6 fold driver pass-limit waste guard
  261214-feat-rationale-query-compact-high-signal-output: S24-I2, S24-I5, S24-I8 rationale thread ownership, ws/do budget, and pagination checks
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a79836aed568eb0f
sage-review-completeness-reviewed: a79836aed568eb0f
---

# Fix Sweep 24 Critical suite failures and Important correctness, performance, and regression gaps

## Background

Immediate review Sweep 24 (`471a7f8dcdd69b30139816c44e1d6e253324c8d6..e00d77f268e71427ab084adf494660c40d7c40f5`, claim commit `e5b616f2a20c`, findings `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/a05cc656-01-findings.md`) returned `outcome: fix` with two reproducible Critical suite failures and eight Important findings across four post-v0.55.9 `develop` feature streams:

1. **Critical — reproducible suite failures (blocking green `develop` suite):**
   - **S24-C1 (`TestCommonCodeHasNoHarnessNameBranch`):** `agents-plugin-tool/internal/wsdashboard/audit_display.go:72-83` switches on literal `"codex"` and `"claude"` when summarizing retained `*wsaudit.Envelope` hook records (`audit_read_routes.go:168,194`, `audit_display.go:17-19,97-109`). Direct `wsdashboard -> wsagent` registration lookup would create a circular import because `wsagent` already imports `wsdashboard` (`agents-plugin-tool/internal/wsagent/runner_queued_inbox.go:6`). `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go:18-49,77-93,599-635` permits narrowly documented persisted-identifier exceptions for decoding retained bytes/envelopes with exact count entries, boundary explanation, declaration comment, and regression fixtures.
   - **S24-C2 (`TestAgyShardStallLogDisabledNormalTimeoutsActive` nil-pointer panic):** All three subtests (`agents-plugin-tool/internal/wsagent/agy_shard_test.go:831-833,878-879,945-946`) wait only for one lead mail and immediately dereference `LastTurn.Result`. Production `finishTurnSettlement` admits mail (`wsagent/spawn.go:409-418`) before checkpointing (`:420`), and staged child settlement closes `TurnOpen` (`:625`) and assigns `LastTurn` (`:634`) afterward. Waiting on mail alone therefore races ahead of `LastTurn` publication.

2. **Important — AGY shard lifecycle, discovery/drain cost, and backpressure coverage:**
   - **S24-I1 (reservation-to-admission sign-in race, `wsagent/holder.go:259-282`):** `holderhub/shards.go:465-480` checks credential generation freshness only through returning a reserved ID. If `AccountSignedIn` completes for the same slot with a live sibling before `Spawn`, `wsagent/credential_refresh.go:55-56` (`holderhub/shards.go:537-584`) drains that shard (`wsholdergo/shard.go:71-75`), and `wsholdergo/child.go:218-225` returns `*wsholdergo.Error{Code: "draining", PreAdmission: true}` (`wsholdergo/types.go:93-106`). `Hub.Spawn` (`holderhub/hub.go:668-687`) retries only `result_expired`, so `wsagent/holder.go:279-282` drops the registration and fails lead/worker start instead of retrying on the refreshed generation (violating Boundary 2 of `261214-feat-agy-acp-single-process-multiplexer`).
   - **S24-I3 (normal shard retirement triggers global `Scan`, `holderhub/events.go:62,503-538`):** Idle expiry or lifetime recycling unlinks the shard record and closes its transport (`wsholdergo/server.go:272-276,294-301,340-354`). The per-client demux waits 100 ms and invokes global `h.Scan()`, which serializes on `startupMu` and re-discovers/authenticates unrelated live holders (`wsholdergo/discovery.go:249-288`), causing `K * M` unrelated reads/dials across `K` staggered retirements and `M` survivors contrary to `performance.md` rules 4–5.
   - **S24-I4 (unrelated admissions/exits repeatedly list and drain surviving foreign shards, `holderhub/operations.go:824-889`):** Startup scan marks foreign generations `drainOnly` and sends `Drain` (`events.go:198-209`) without recording acknowledged drain state. Later unrelated `endAdmission` (`hub.go:752-760`) and persisted exits (`events.go:915-916`) wake `retireOtherHashes`, which re-lists (`:868-870`) and re-drains (`:877-878`) every live survivor while holding `scanMu`, then resets eligibility (`:886-889`).
   - **S24-I7 (ineffective blocked-writer backpressure test oracle, `acpshard/host_test.go:1516-1530`):** `TestMuxHostQueueOverflowUnderBlockedPhysicalPipe` rechecks the queue-length condition already true at `:1509-1513`, so `vp2` can trigger overflow before `vp1` enters the wait branch at `acpshard/host.go:497-509`, and no test verifies normal space-release delivery of a waiting frame.

3. **Important — compaction fold waste (`S24-I6`):**
   - **S24-I6 (`wsagent/compaction_fold.go:247-308`):** The fold driver purchases an inference call (and potentially a repair) for a non-final intermediate window even on the final allowed pass (`!w.Final && pass == foldPassLimit(f.MaxPasses)`), although only `w.Final` can publish (`:295-301`), discarding all work at `:308-310`. `compaction_fold_driver_test.go:375-404` currently asserts eight/three wasted calls on pass exhaustion.

4. **Important — rationale thread ownership, `ws/do` 4 MiB pre-marshal budget, and pagination oracle (`S24-I2`, `S24-I5`, `S24-I8`):**
   - **S24-I2 (`wsrationale/commits.go:82-84,200,243-264`, `site.go:140-144`):** `prioritizeStems` uses `c.paths` to prioritize touched ticket documents per settled decision `(4168)`, but site queries supply only the tracked source file and pickaxe (`-S` without `--pickaxe-all`) omits untouched ticket paths, causing the same multi-stem commit to move to a different canonical thread depending on query mode.
   - **S24-I5 (`mcp/server_dispatch_git_worktree.go:220-233`, `wsrationale/format.go:338-360`):** `pageLen` (`rationale.go:643-648`) expands even `limit=1` to a full date/pointer group, and full `ws/do` JSON repeats shared path lists per bullet and marshals the entire payload before `budget.Fits` checks the 4 MiB ceiling, allowing huge transient allocations before failing closed.
   - **S24-I8 (`wsrationale/compact_test.go:424-455`):** `boundedWalk` counts visits from the pre-render cursor-derived input subset instead of the decoded page records, so duplicate/skipped bullets on a trimmed 32 KiB full-detail page would still pass contrary to decision `(4169)`.

## Decisions

- **Scope — Sweep 24 autonomous repair (2C + 8I, T0 transparent):** Fix all two Critical and eight Important findings from Sweep 24 (`a05cc656-01-findings.md`) in a single `impl/develop/*` branch to restore a green `develop` test suite and close Sweep 24 (`471a7f8d..e00d77f2`). No MCP tool/argument, `/mcp` hello, shared-store on-disk shape, wire error protocol, tracker event, or config/rsrc manifest changes (`T0 transparent`).
- **Minor follow-ups deferred to ledger:** Sweep 24 Minor findings `S24-M1` through `S24-M5` remain out of scope for this ticket and will be logged as review `followups` when stamping the Sweep 24 ledger entry.
- **Preserve settled parent-ticket contracts:**
  - Preserve `TestAuditDisplayHooks` silent-success and informative-hook visibility (`261215-feat-filter-unreadable-thinking-and-noop-hook-audit-rows`).
  - Preserve production settlement ordering (`mail.admit` before `commitTurnHolding`) while fixing all three `TestAgyShardStallLogDisabledNormalTimeoutsActive` subtests (`S24-C2`).
  - Preserve existing wire error `*wsholdergo.Error{Code: "draining", PreAdmission: true}` (`wsholdergo/child.go:220`, `types.go:93-106`) as the retry discriminator for `S24-I1`; keep shutdown and `Uncertain` outcomes terminal (`wsholdergo/types.go:90-92`).
  - Preserve decision `(4168)` (canonical single-thread ownership prioritizing touched ticket docs, honoring explicit stem filters, without altering existing displayed path projections or search commands) for `S24-I2`, and decision `(4169)` (zero-skip/zero-duplicate 32 KiB full-detail pagination, keeping hidden-count accounting compact-only) for `S24-I8`.
  - Preserve `S24-I5` whole-group pagination and full-mode lossless semantics while failing closed via `budget.Exceeded` before full materialization (including the trailing newline).
  - For `S24-I6`, preserve zero published progress and deterministic fallback on `pass_limit`, and preserve feasible replanning where prior-summary or preview changes shrink later windows; reject any non-final window on the last allowed pass (`!w.Final && pass == foldPassLimit(f.MaxPasses)`) before `Attempts++`/inference, and avoid unsound `w.Windows` early-exit heuristics.

- (4571) S24-I5. Observe the cutoff before full serialization and count the trailing newline in the dispatch budget. Rejected: checking only the error, since the current dispatcher already rejects the fully serialized response (`mcp/server_dispatch_git_worktree.go:226-231`).
- (4572) S24-I6. Exercise the existing shrinking replan with `MaxPasses=4`. Rejected: relying only on the default eight passes, which cannot expose rejection of a final window at the cap (`wsagent/compaction_fold_driver_test.go:296-330`).
- (4573) S24-I4. Use a generation-local revision or equivalent to preserve a newer exit acknowledgement during inventory. Rejected: unconditionally clearing dirty state after a successful inventory, since an older result can erase the wake after persistence and Ack (`holderhub/events.go:908-916`, `holderhub/operations.go:631-654`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **File-size boundaries (verified via `wc -c` at `c051b41e438a`):**
  - `agents-plugin-tool/internal/wsagent/harness_name_scan_test.go` (42,248 B, above 40 KiB `size_soft_limit`): keep the persisted-identifier allowlist addition minimal (exact count-1 entries and concise boundary comment only).
  - `agents-plugin-tool/internal/wsagent/agy_shard_test.go` (40,053 B, 907 B below 40 KiB `size_soft_limit`): keep the shared wait helper compact or place it in a sibling test file so `agy_shard_test.go` does not cross 40,960 B.
  - `agents-plugin-tool/internal/acpshard/host_test.go` (57,856 B, above 40 KiB `size_soft_limit`): keep the in-place `TestMuxHostQueueOverflowUnderBlockedPhysicalPipe` fix minimal and place any new space-release backpressure regression test in a sibling file (e.g., `agents-plugin-tool/internal/acpshard/host_backpressure_test.go`).
  - `agents-plugin-tool/internal/wsdashboard/frontend-audit-rows.test.js` (106,228 B, above 80 KiB `size_hard_limit`): do not modify or grow this file.
- Maintain Go 1.23.0 module compatibility (`agents-plugin-tool/go.mod:3`), follow `rule.unified-test-wait-criteria` (zero new raw sleeps/timers/timeout literals or `testwait-baseline` rows), and pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Follow `policy.exec-locked-discipline` (never pass `lane`; use `exec.shell`/`exec.run` for narrow targeted `-run` checks and `exec.locked` for `-race` package suites).
- Keep review focused on practical impact per `pref.lead-cut-codex-edgecase-loops`: obtain one clean independent `code-review-lite` pass before closing the ticket and reporting `done` + `next: merge` (Sweep 24 targeted repair-diff re-review runs separately after merge prep).

## Prior Decisions

- 261215-feat-filter-unreadable-thinking-and-noop-hook-audit-rows (2026-12-15, Decisions): "Classify hooks as uninformative when `phase == started` (Codex `hook/started`, Claude `hook_started`) or when completion is silent success" — bearing: constrains
- 261214-feat-agy-acp-single-process-multiplexer (2026-12-15, Decisions): "reattached sessions finish cleanly while new spawns/restarts open a fresh shard host with updated credentials and stale shards drain and exit." — bearing: constrains
- 261215-feat-compaction-balanced-sequential-folding (2026-12-15, Decisions): "keep summary_pass = 0 plus existing deterministic fallback and <dialog> excerpt on pass-cap exhaustion" — bearing: constrains
- 261214-feat-rationale-query-compact-high-signal-output (2026-12-15, Decisions): "among the record's stems restricted to the active `stems` filter minus `exclude_stem`, pick the stem whose ticket document (under the configured ticket root) the commit touches" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/audit_display.go, agents-plugin-tool/internal/wsagent/{harness_name_scan_test.go,agy_shard_test.go,holder.go,compaction_fold.go,compaction_fold_driver_test.go}, agents-plugin-tool/internal/holderhub/{events.go,operations.go}, agents-plugin-tool/internal/acpshard/{host.go,host_test.go}, agents-plugin-tool/internal/wsrationale/{commits.go,site.go,format.go,compact_test.go}, agents-plugin-tool/internal/mcp/server_dispatch_git_worktree.go |
| scope.surface | cross-module | wsagent imports wsdashboard, shard admission goes through holderhub/wsholdergo, mcp dispatch formats wsrationale results across internal packages with T0 preservation |
| scope.new_public_symbol | unknown | S24-I5 may add an exported strict-budget formatter in internal/wsrationale for internal/mcp; all other repairs use internal helpers or existing contracts |
| scope.new_type_contract | no | T0 transparent: preserves MCP schemas, /mcp hello, on-disk audit/store shapes, *wsholdergo.Error draining wire contract, and existing rationale/compaction semantics |
| scope.test_surface | new-files | modifies existing tests across wsagent, holderhub, acpshard, wsrationale, mcp and adds a new sibling test file for S24-I7 (e.g. agents-plugin-tool/internal/acpshard/host_backpressure_test.go) |
| complexity.reuse_points | confirmed | harness_name_scan_test.go allowlist, wstestutil.Wait, ShardHost.LaunchShard/r.slotCredGen/*wsholdergo.Error, shardRetiredOnDisk/retireOtherHashes, prioritizeStems, budget.Fits/Exceeded, boundedWalk |
| complexity.side_effect_risk | high | touches AGY shard credential-gen retry, shard disconnect/retirement and foreign-shard drain tracking under scanMu, compaction fold pass-limit guard vs overflow replans, and ws/do pre-marshal budgeting |
| risk.correctness | high | concurrency races in holder/shard admission and retirement, fold pass-limit vs overflow replanning, multi-mode canonical stem ownership, and fail-closed ws/do byte accounting |
| risk.fit | moderate | spans six internal Go packages while preserving parent contracts: TestAuditDisplayHooks, Boundary 2, (4168), (4169), wsagent -> wsdashboard import direction, and file-size caps |
| risk.test | high | unblocks two Critical suite failures including TestAgyShardStallLogDisabledNormalTimeoutsActive race and adds race/backpressure/budget regressions under unified wait criteria and size soft limits |
| risk.security_or_contract | moderate | preserves T0 wire compatibility, AccountSignedIn credential-gen isolation on pre-admission draining retry, terminal Uncertain spawn semantics, and fail-closed 4 MiB ws/do budget |

## Phases

### Phase 1: Fix Sweep 24 Critical suite failures and Important correctness, performance, and test gaps

1. **Critical suite unblockers (`S24-C1`, `S24-C2`):**
   - **S24-C1 (`wsdashboard/audit_display.go`, `wsagent/harness_name_scan_test.go`):** Because `wsagent` imports `wsdashboard` (`runner_queued_inbox.go:6`), document `wsdashboard/audit_display.go:72-83` as a retained persisted-audit-envelope decoder boundary, add exact count-1 persisted-identifier entries for `"codex"` and `"claude"` in `wsagent/harness_name_scan_test.go` with the required declaration comment naming the retained-envelope boundary (`harness_name_scan_test.go:39-49,69-71,631-635`), and verify `TestCommonCodeHasNoHarnessNameBranch` and `TestAuditDisplayHooks` (both silent success and informative hook visibility) pass.
   - **S24-C2 (`wsagent/agy_shard_test.go`):** Update all three subtests in `TestAgyShardStallLogDisabledNormalTimeoutsActive` (`:831-833,878-879,945-946`) to wait via `wstestutil.Wait` on a closed-turn record snapshot satisfying `!TurnOpen && LastTurn != nil` before asserting `LastTurn.Result` and lead mail, keeping production settlement order intact and keeping `agy_shard_test.go` under 40,960 B.

2. **AGY shard lifecycle, discovery/drain cost, and backpressure coverage (`S24-I1`, `S24-I3`, `S24-I4`, `S24-I7`):**
   - **S24-I1 (`wsagent/holder.go:257-282`):** Extend bounded credential-generation handoff through `LaunchShard -> binding -> Spawn`. On a definite pre-admission draining refusal (`errors.As` to `*wsholdergo.Error` with `Code == "draining" && PreAdmission && !Uncertain`), refresh credentials at the raised generation floor, cleanly unbind/rebind child and audit registration, and retry within a small bounded attempt cap. Keep shutdown and ambiguous/`Uncertain` spawn outcomes terminal. Add a regression test pausing after successful `LaunchShard` reservation while a live sibling holds the shard, completing `AccountSignedIn` for that slot, and asserting transparent start on the replacement generation.
   - **S24-I3 (`holderhub/events.go:60-62,477-538`, `holderhub/operations.go:894-898`):** In the shard disconnect path, retain generation/client identity and consult targeted `ShardRetired` before scheduling global `h.Scan()`. When the generation is confirmed retired, retire only that generation under existing client, setup, and admission guards while preserving queued exit persistence and pending acknowledgements. For unexpected disconnects of live shards, target redial at the retained endpoint and coalesce broader fallback scans. Extend `TestShardLifetimeReplacement` to count directory reads and unrelated sibling accesses across automatic generation retirement.
   - **S24-I4 (`holderhub/events.go:198-209,915-916`, `holderhub/hub.go:752-760`, `holderhub/operations.go:824-889`):** Track per-generation acknowledged-drain state plus inventory-dirty / bounded-retry eligibility for live foreign shards. Record acknowledged initial `Drain`, mark a generation dirty only on its own exit (including the wake after successful persistence and Ack), reconnect, or unresolved drain/inventory failure (with bounded retry), and clear dirty only for the revision covered by a successful inventory so unrelated admissions or exits on other slots do not re-list or re-drain surviving foreign shards under `scanMu`. Add a test counting `List` and `Drain` RPCs while a live foreign shard survives repeated sequential admissions on another slot. Also pause an in-flight inventory, complete persistence and Ack for that generation, then release the stale response and verify that retirement rechecks the generation without another unrelated wake (4573).
   - **S24-I7 (`acpshard/host.go:497-509`, `acpshard/host_test.go:1516-1530`, sibling test file):** Add a causal test hook signaled inside the full-queue wait branch of `host.go:497-509` after capturing the wait channels. In `TestMuxHostQueueOverflowUnderBlockedPhysicalPipe`, wait for that signal before triggering sibling overflow and require the pending write to fail with `io.ErrClosedPipe`. In a sibling test file (to avoid growing `host_test.go`), add a normal space-release test asserting delivery of the pending frame when queue space opens.

3. **Compaction fold pass-limit guard (`S24-I6`):**
   - **S24-I6 (`wsagent/compaction_fold.go:242-310`):** Immediately after selecting window `w` and before incrementing `Attempts` or calling inference/repair, return `pass_limit` without making an LLM call when `!w.Final && pass == foldPassLimit(f.MaxPasses)` (and only add an earlier stop if backed by a proven sound lower bound across all prior-summary and preview replans). Preserve zero published progress and deterministic fallback. Update `compaction_fold_driver_test.go:375-404` for the skipped final-pass waste, check `compaction_overflow_test.go:136,158-165` and `retired_summary_restart_test.go:249-256,285-292` to preserve overflow-replan coverage, and run `TestSummaryFoldDriverReplansAfterMerge` with `MaxPasses=4` (4572). Require the five-window projection to shrink and publish the complete summary on the fourth pass.

4. **Rationale thread ownership, `ws/do` pre-marshal budget, and pagination oracle (`S24-I2`, `S24-I5`, `S24-I8`):**
   - **S24-I2 (`wsrationale/commits.go:82-84,200,243-264`, `site.go:140-144`):** Supply bounded complete ticket-touch evidence for multi-stem commits in `site` and `pickaxe` modes separately from the displayed `c.paths` projection, preserving existing search commands, displayed path projections, and explicit stem filters. Add regression tests proving normal, site, and pickaxe queries all assign the same multi-stem commit to ticket B under decision `(4168)` while honoring explicit stem filters.
   - **S24-I5 (`wsrationale/format.go:338-360`, `mcp/server_dispatch_git_worktree.go:220-233`):** Bound full-detail JSON byte measurement incrementally up to `budget.Max()` (including the trailing newline) before materializing the full JSON payload/string, failing closed with `budget.Exceeded` without truncating a whole group. Exercise the inner `ws/do` dispatch with a shared-path group and `limit=1` (4571). Assert measurement stops before processing the entire oversized group and no full payload is serialized. Verify byte-for-byte success when JSON plus newline exactly fits, and `budget.Exceeded` with no payload when the newline alone pushes it one byte over. An early cutoff may report the unknown size via `wsdo/budget.go:87-98`.
   - **S24-I8 (`wsrationale/compact_test.go:424-455`):** In `boundedWalk` / `TestFullDetailByteBoundPages`, tally the actual decoded pointer/text multiset across emitted full-detail pages and compare against fixture expectations (rejecting both duplicates and skipped records per decision `(4169)`), keeping hidden-count accounting specific to compact mode.

5. **Verification (from `agents-plugin-tool/`):**
   - `gofmt -l` on touched Go files; `go vet ./internal/wsdashboard/... ./internal/wsagent/... ./internal/holderhub/... ./internal/acpshard/... ./internal/wsrationale/... ./internal/mcp/...` and `GOOS=windows go vet` on the same packages.
   - `go test -race -count=1 -run '^(TestCommonCodeHasNoHarnessNameBranch|TestAgyShardStallLogDisabledNormalTimeoutsActive|TestSummaryFold|TestPooledSummaryOverflowRotationLifecycle|TestCompactionOverflow|TestRetiredSummaryRestart)' ./internal/wsagent` (plus `-count=5` on `TestAgyShardStallLogDisabledNormalTimeoutsActive` and the new `S24-I1` sign-in race test).
   - `go test -race -count=1 -run '^(TestAuditDisplayHooks)' ./internal/wsdashboard` and full `go test -race -count=1 ./internal/wsdashboard`.
   - `go test -race -count=1 ./internal/holderhub ./internal/acpshard ./internal/wsrationale`.
   - `go test -race -count=1 -run 'Rationale' ./internal/mcp` (including the new `S24-I5` `ws/do` budget test).
   - `go test -count=1 -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil`.
   - Obtain one clean independent `code-review-lite` pass on the complete diff before closing the ticket and reporting `done` + `next: merge`.
