---
title: 스윕 26 수선 — 텔레메트리 리셋 스냅샷·계정 전환 일관성 및 MCP 병렬 테스트 대기 기준선·격리
related:
  261215-feat-telemetry-custom-range-reset-window-and-heatmap-filters: follow-up (repairs S26-I1 and S26-I2 from Immediate Sweep 26)
  261214-refactor-mcp-short-test-diet-and-parallelism: follow-up (repairs S26-I3 and S26-I4 from Immediate Sweep 26)
  261214-refactor-legacy-go-testwait-baseline-burndown: coordinate removed testwait-baseline rows from S26-I3
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f63572b10bfa9647
sage-review-completeness-reviewed: f63572b10bfa9647
completed: 2026-12-16
---

# Fix Immediate Sweep 26 Telemetry Reset/Slot Races and MCP Parallel Test Isolation

## Background

Immediate Sweep 26 (`68f63cf8d8e91ea1554f7a26a26dcc51ff62ae9a..edffbb4764426b4c0d396ccc359c6460a03a31a1`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@4798766c/review-paths/fd608568-01-findings.md`) passed all 7 declared suite commands on the first run with zero Critical findings and surfaced four bounded Important findings introduced by `261215-feat-telemetry-custom-range-reset-window-and-heatmap-filters` (`cc4e3d0deb4d`) and `261214-refactor-mcp-short-test-diet-and-parallelism` (`55eaa9e98c1f`):

1. **`S26-I1` — Selected reset clock changes under an applied interval (`agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js:466-475, 504-519, 605, 635-644, 696-699`):**
   - Decisions `(4650)` and `(4651)` require exact five-hour results for the selected reset, slot, and family with explicit user selection (no automatic query on refresh).
   - Because the reset option key at lines `466-475` tracks only `(slot, group)`, applying an exact `5H reset` choice (such as AgY Gemini at timestamp `T1`) and then receiving a `/rail/usage?history=1` refresh with a later reset timestamp `T2` rebuilds the menu and silently displays/selects `T2` while the rendered table, totals, and status still show the `T1` interval. Selecting that already-selected option again does not fire a native `change` event. Similarly, a refresh with a missing reset can relabel the currently active applied result as unavailable.

2. **`S26-I2` — Quota and slot identities can come from different accounts (`agents-plugin-tool/internal/wsdashboard/plan_usage.go:367-412, 1254, 1273`, `plan_usage_token_matrix.go:616-622`, `plan_usage_telemetry_slots.go:98-123, 169-182`):**
   - Decisions `(4651)`, `(4652)`, and `(4663)` require each reset clock and unified Codex/Werk account identity to match the active slot.
   - History snapshots `entries` at `plan_usage.go:1254`, builds other views, and then calls `tokenMatrixView` at `1273`. If `invalidateSlots` (`367-412`) switches the active account (Codex/Werk or independent AgY) in that window, the slot projection attributes outgoing account A's Werk union and reset clock to incoming account B, hides the separate Werk option, and offers an invalid reset. The generation check at `plan_usage_telemetry_slots.go:169-182` covers only the exact telemetry query, not history.

3. **`S26-I3` — Parallelized tests retain timing-dependent baseline waits (22 baseline rows across 16 modified functions in 13 files under `agents-plugin-tool/internal/mcp/`):**
   - Decision `(4255)` of `261214-refactor-mcp-short-test-diet-and-parallelism`, `rule.unified-test-wait-criteria`, and `ai-docs/manuals/testing.md:7` explicitly require migrating baseline-bearing test functions when edited and deleting their rows from `internal-mcp-01.tsv` (5 rows) / `internal-mcp-2612-01.tsv` (17 rows) in the same commit.
   - The parallelism change increased scheduling contention and left fixed windows (`250ms` absence checks, `2s` deferred-write waits, etc.) across 22 retained baseline entries in 16 modified functions:
     - `dashboard_inbox_test.go:383, 389` — `TestDashboardInboxDrainNudgesOnlyAfterClaiming`
     - `intake_order_test.go:60` — `TestSummaryIngressTracksAbandonedLegacyAndActualDeferredWrite`
     - `server_exec_hosted_unix_test.go:125` — `TestHostedExecDetachedProcessIsOutsideTheGuarantee` (modified Unix Python fixture, sequential and skipped in short mode)
     - `whiteboard_nudges_test.go:438, 462` — `TestWhiteboardNudgePreciseTimerAndPokeWithoutPages`
     - `whiteboard_retirement_test.go:242, 250, 543` — `TestWhiteboardStoresTrySweepDirSerializesAdmission`, `TestWhiteboardRetirementDrainOrderingAndDedup`
     - `worktree_acquire_concurrent_test.go:86, 262, 360` — `TestWorktreeAcquireProcessHelper`, `TestWorktreeAcquireConcurrentProcesses`, `TestWorktreeAcquireLockTimeoutAndCancellation`
     - `worktree_acquire_lock_test.go:114` — `TestWorktreeAcquireScanReleasesRepoTransactionAndSerializesClaims`
     - `worktree_acquire_safety_test.go:86` — `TestWorktreeAcquireGateHook`
     - `worktree_hooks_test.go:53` — `TestWorktreeHookHelperProcess`
     - `worktree_identity_invalidation_test.go:21` — `TestWorktreeMutationInvalidatesIdentityAndParallelAliases`
     - `worktree_list_parallel_test.go:303` — `TestWorktreeListHandlerPropagatesContext`
     - `worktree_release_lock_test.go:126` — `TestWorktreeReleaseContentionBeforeGitDiscovery`
     - `worktree_trash_test.go:361` — `TestPoolTrashSweep`

4. **`S26-I4` — A parallel test shuts down other mailbox fixtures (`agents-plugin-tool/internal/mcp/mailbox_remote_test.go:541-547`):**
   - `TestMailboxRemoteAcceptedDespiteHistoryTransactionFailure` runs with `t.Parallel()` and invokes process-global `wsmailbox.ClosePersistent()` inside its `afterSend` hook (`internal/wsmailbox/memstore.go:154-196, 265-309`), closing all registered persistent stores across sibling concurrent fixtures with distinct cache roots.

## Decisions

All four repairs are bounded autonomous immediate-sweep bug fixes under `### Immediate sweep` and `AGENTS.md` Approval Protocol auto-proceed, restoring settled Decisions `(4650)`, `(4651)`, `(4652)`, `(4663)`, `(4660)`, `(4255)`, `rule.unified-test-wait-criteria`, and `261214-refactor-mcp-short-test-diet-and-parallelism` parallel-isolation constraints with zero user-facing policy changes:

- **`S26-I1` — Preserve applied reset timestamp in the selected View D snapshot and keep replacement clocks explicitly selectable:**
  - Key applied 5H reset state and menu option identity by `(slot, group, resetsAt)` (not just `(slot, group)`), so the selected dropdown label/timestamp, rendered interval, totals, and status always match each other after `/rail/usage?history=1` refreshes.
  - When a refresh advertises a newer `resetsAt` (`T2`) while `T1` is applied: fire **zero** automatic telemetry queries (`(4650)`), retain `T1` as the selected option (visibly representing the applied/prior clock matching the rendered table), and present `T2` as a distinct selectable option so selecting `T2` fires a native `change` event and dispatches **exactly one** telemetry query.
  - When a refresh drops `resetsAt` (missing reset) while `T1` is applied: retain the applied `T1` snapshot and its active result without falsely relabeling the applied result as unavailable, keep any newly listed unavailable live choice disabled/unavailable per `(4651)`, and fire zero automatic queries.
  - Preserve `< 40,960 B` file size budget on touched JS files (`(4660)`).
  - Extend `agents-plugin-tool/internal/wsdashboard/usage-telemetry.test.js:230-237` to assert timestamp, interval, and totals stay matched after refresh with zero automatic queries, selecting the replacement fires exactly one request and updates all three together, and a missing reset preserves the applied result without relabeling it unavailable.
  - *Rejected:* Auto-fetching `T2` on refresh (violates `(4650)` explicit-click query contract); mutating the selected `<option>` in place without changing the applied data (desyncs clock vs totals and prevents native `change`).

- **`S26-I2` — Snapshot history entries and active slot identities atomically (or validate generation and retry) across Codex/Werk and AgY:**
  - Ensure `/rail/usage?history=1` builds `entries` and active slot/account identities (including both unified Codex/Werk active identities and independent AgY active account/slot identities) from one consistent snapshot/generation, or validates generation across the projection and discards/retries stale projections before returning.
  - **(4588) [announced]** Keep the `tokenMatrix` and slot projection in `/rail/usage?history=1` RAM-only with no additional disk I/O (`plan_usage_token_matrix.go:597-599`, (4654)). Preserve existing credential checks (`plan_usage.go:845,959-960`) and cached history behavior (`plan_usage_history_test.go:486-531` requires one stat and no reads per unchanged Codex five-hour poll with an entry).
  - Add a controlled concurrency regression test covering account switches between entries capture and slot/matrix projection (both Codex/Werk unified-to-unrelated switch and independent AgY switch), proving incoming account B never inherits outgoing account A's reset clock or Werk union and never hides a separate Werk option.
  - *Rejected:* Guarding only the exact telemetry query endpoint while allowing history to combine entries and active slot identities across different generations.

- **`S26-I3` — Migrate all 22 retained baseline waits across the 16 modified `internal/mcp` test functions and delete their baseline rows:**
  - Replace all 22 retained raw waits across the 16 listed functions (and verify any modified Unix Python fixture per `ai-docs/manuals/testing.md:7`) with `wstestutil.Wait*` for positive completion, causal barriers (or justified inline `// testwait:allow-negative <reason>` only for irreducible negative/quiescence checks), and fake clocks or `ShortTimeoutContext`/`ShortTimeoutTimer` (`<= 2s`) for deliberate expiry.
  - Delete all 22 corresponding rows from `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-mcp-01.tsv` and `internal-mcp-2612-01.tsv`, and list every removed row in `### Result` so `261214-refactor-legacy-go-testwait-baseline-burndown` stays synchronized.
  - *Rejected:* Retaining baseline rows for newly parallelized functions or adding new baseline rows (forbidden by `(4255)` and `rule.unified-test-wait-criteria`).

- **`S26-I4` — Isolate persistent store shutdown in `TestMailboxRemoteAcceptedDespiteHistoryTransactionFailure`:**
  - **(4589) [technical]** Keep `t.Parallel()` and retain the fixture's `*wsmailbox.Persistent` from `mailbox_remote_test.go:49`. Call its idempotent `Close()` in `afterSend` before disrupting the owning ring (`internal/wsmailbox/memstore.go:182-196`). This isolates the failure within the existing test fixture.
  - Verify directly that a second fixture with a distinct cache root remains persistent during the accepted send's history failure. Successful mailbox access alone can mask a transient reopen.
  - Rejected: Process-global `wsmailbox.ClosePersistent()` even in a sequential test, because it also closes the sibling created inside the regression.

- **Compatibility Tier — T0 transparent:**
  - Pure internal JS state/dropdown fix, Go in-memory snapshot consistency fix, and Go/JS test isolation & wait-criteria fixes. Zero changes to MCP tool schemas, `/mcp` hello, shared SQLite/ring on-disk schemas (`wsmeta.SchemaVersion = 1` unchanged, `tokenMatrixHourlyRow` unchanged), tracker event shapes, or shipped plugin manifests.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Preserve `< 40,960 B` file size budget (`(4660)`) on edited JS/Go files; `plan_usage.go` already measures 42,719 B at `3cd3849351`. Split related logic into sibling files as needed under (4660) and update asset registration and parity checks for JS splits.
- Maintain Go `1.23.0` module compatibility (`agents-plugin-tool/go.mod:3`; no Go 1.24+ APIs such as `t.Context()`), Windows + macOS + Linux test parity (`GOOS=windows GOARCH=amd64 go vet`), and zero `exec.Command("node")` in untagged Go tests.
- Strictly enforce `rule.unified-test-wait-criteria` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestJSTestwaitRatchet` must pass with zero new baseline rows and zero stale rows).
- Follow `policy.exec-locked-discipline` (never pass `lane`; use `ws/exec.shell` for fast narrow checks and `ws/exec.locked` for `-race` / multi-package / frontend build & verify runs).
- Keep minor follow-ups `S26-M1..S26-M9` out of scope (tracked via Sweep 26 ledger follow-up metadata) and keep review focused on practical impact per `pref.lead-cut-codex-edgecase-loops`. Obtain one clean independent `code-review-lite` pass before closing the ticket and reporting `done` + `next: merge`.

## Prior Decisions

- a1d67b0b37 (2026-12-16, commit): "Phase 1 limits disk-backed telemetry to explicit selections." — bearing: constrains
- 261215-feat-telemetry-custom-range-reset-window-and-heatmap-filters (2026-12-16, commit): "Phase 1 of 261215-feat-telemetry-custom-range-reset-window-and-heatmap-filters keeps ordinary history and unfiltered presets on RAM." — bearing: constrains
- 261214-refactor-mcp-short-test-diet-and-parallelism (2026-12-15, commit): "Constraints: test-only edits; approved mechanisms only" — bearing: constrains
- 29f587a3e5 (2026-12-10, commit): "Remote dispatch precedes the mailbox transaction so failed sends cannot publish false sent-history." — bearing: constrains
- `261215-feat-telemetry-custom-range-reset-window-and-heatmap-filters` § Approved Visual Contract (4672) defines View D in text. The approved live review has no static reference asset.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 touches usage-token-view-d.js, plan_usage*.go, MCP tests and two baseline TSVs |
| scope.surface | cross-module | wsdashboard history projection and wsmailbox persistent lifecycle used by MCP tests |
| scope.new_public_symbol | no | Phase 1 repairs existing controls and snapshot logic; existing Persistent.Close supports isolation |
| scope.new_type_contract | no | Existing telemetry payload and mailbox interfaces retained by Decisions T0 |
| scope.test_surface | existing | usage-telemetry.test.js, plan_usage_telemetry_test.go, mailbox_remote_test.go and 13 listed MCP test files |
| complexity.reuse_points | confirmed | wstestutil primitives; Persistent.Close at internal/wsmailbox/memstore.go#L181-L196; detectGeneration at plan_usage_telemetry_slots.go#L172-L180 |
| complexity.side_effect_risk | moderate | Account-switch projection and global mailbox shutdown affect concurrent readers and sibling fixtures |
| risk.correctness | high | History can associate outgoing account reset and Werk union with an incoming account |
| risk.fit | moderate | Reset option identity must match applied data while preserving explicit query triggers |
| risk.test | high | 22 baseline rows in 16 modified functions include scheduling-sensitive and nested timeout sites |
| risk.security_or_contract | moderate | Preserve account attribution, RAM-only telemetry projection, and unchanged telemetry response/store contracts |

## Phases

### Phase 1: Repair Sweep 26 telemetry snapshot/account-switch races (S26-I1, S26-I2) and MCP parallel test waits/isolation (S26-I3, S26-I4)

1. **Track A — Telemetry View D reset snapshot & account-switch consistency (`agents-plugin-tool/internal/wsdashboard/`):**
   - **S26-I1:** Update `assets/usage-token-view-d.js` so reset choice keys and applied snapshot tracking include exact `resetsAt`. Keep the applied `T1` clock selected and consistent with rendered interval/totals/status across refreshes (zero automatic queries), keep any newer `T2` clock as a distinct selectable option that fires a single telemetry query on native `change`, and keep applied `T1` active when live `resetsAt` disappears while disabled/unavailable applies only to live missing choices. Extend `usage-telemetry.test.js` accordingly and preserve `< 40,960 B` file budget.
   - **S26-I2:** Update `plan_usage.go`, `plan_usage_token_matrix.go`, and `plan_usage_telemetry_slots.go` so `/rail/usage?history=1` snapshots `entries` and active slot/account identities (Codex/Werk and independent AgY) atomically from one generation (or validates generation and discards/retries stale projections) while keeping telemetry projection in RAM and adding no disk I/O under (4588). Add a controlled account-switch concurrency test proving incoming slot B never inherits outgoing slot A's reset clock or Werk union.

2. **Track B — `internal/mcp` parallel test wait-criteria migration & mailbox store isolation (`agents-plugin-tool/internal/mcp/`, `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/`):**
   - **S26-I3:** Migrate all 22 retained baseline waits across the 16 listed modified functions in the 13 `internal/mcp/*_test.go` files (and verify any modified Unix Python fixture per `testing.md:7`), remove all 22 matching rows from `internal-mcp-01.tsv` and `internal-mcp-2612-01.tsv`, and record every removed row in `### Result`.
   - **S26-I4:** Fix `TestMailboxRemoteAcceptedDespiteHistoryTransactionFailure` in `mailbox_remote_test.go:541-547` by closing only its own persistent handle under (4589). Keep the accepted remote reply and history error assertions. Directly verify that a sibling store stays persistent throughout this failure.

3. **Verification (from `agents-plugin-tool/`):**
   - `gofmt -l` on touched Go files and `git diff --check`.
   - Native and `GOOS=windows GOARCH=amd64` `go vet` across `./internal/wsdashboard/...`, `./internal/mcp/...`, `./internal/wstestutil/...`.
   - `node frontend/build.mjs --install` (if frontend/assets rebuilt), `npm run --prefix frontend verify`, `python3 scripts/generate-package-assets.py --check`, and `node --test internal/wsdashboard/usage-telemetry.test.js internal/wsdashboard/usage-token-matrix.test.js`.
   - Compare the View D result capture side by side with the linked Approved Visual Contract for reset groups and slots. Exercise native selection after refresh with a replacement or missing clock.
   - `go test -race -count=3 ./internal/wsdashboard -run 'TestTelemetry|TestPlanUsage'` (including the new S26-I2 concurrency tests).
   - `go test -race -count=3 ./internal/mcp -run '^(TestDashboardInboxDrainNudgesOnlyAfterClaiming|TestSummaryIngressTracksAbandonedLegacyAndActualDeferredWrite|TestHostedExecDetachedProcessIsOutsideTheGuarantee|TestWhiteboardNudgePreciseTimerAndPokeWithoutPages|TestWhiteboardStoresTrySweepDirSerializesAdmission|TestWhiteboardRetirementDrainOrderingAndDedup|TestWorktreeAcquireProcessHelper|TestWorktreeAcquireConcurrentProcesses|TestWorktreeAcquireLockTimeoutAndCancellation|TestWorktreeAcquireScanReleasesRepoTransactionAndSerializesClaims|TestWorktreeAcquireGateHook|TestWorktreeAcquireSlowHookRetainsReservation|TestWorktreeHookHelperProcess|TestWorktreeHookTimeoutFails|TestWorktreeMutationInvalidatesIdentityAndParallelAliases|TestWorktreeListHandlerPropagatesContext|TestWorktreeReleaseContentionBeforeGitDiscovery|TestPoolTrashSweep|TestMailboxRemote)'` (using Go 1.23.12 toolchain if Go 1.26 Darwin TSan flakes appear).
   - `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'` and `go test -count=1 ./internal/frontendcontract -run '^TestJSTestwaitRatchet$'`.
   - Obtain one clean independent `code-review-lite` pass on the complete diff before closing the ticket and reporting `done` + `next: merge`.

### Result (9cb34ed35c) - 2026-12-16

- View D keeps the applied slot, family and reset timestamp together. Refresh keeps at most one additional selected clock alongside the live option. Selecting the replacement issues one query. A missing live clock stays disabled. A response that spans a clock change supplies the actual reset via its start time plus five hours.
- History now captures usage entries and an owned slot map under one lock. The Codex/Werk and independent AgY switch tests reproduced both mismatches before the fix and passed afterward. A generation change during credential detection discards that poll's entries and matrix without extra file reads. The next poll takes a fresh snapshot. The RAM-only projection and cached Codex history tests passed. Moving entry and quota helpers into `plan_usage_entries.go` reduced `plan_usage.go` to 39,553 bytes. All changed Go and JS files are under 40,960 bytes.
- The MCP tests use shared waits, ordered handoffs and deliberate short expiry. The detached Python child acknowledges a signal after the parent job stops. The parallel mailbox test closes only the owning handle and verifies the sibling's registered instance by identity. The fixes remain T0 with unchanged storage and wire formats.

#### Verification

- Formatting and diff checks passed. Native and Windows amd64 vet passed for wsdashboard, mcp and wstestutil. The requested Go 1.23.12 race filters passed three times with 312 dashboard and 78 MCP top-level passes, zero skips. TestTestwaitRatchet, TestWindowsTestStaticGuards and TestJSTestwaitRatchet passed with no new or stale baseline entries.
- Frontend build, verify, asset parity and both focused Node suites passed. The 3 Chromium tests skipped among 4,270 frontend tests passed separately with Playwright enabled. All 27 focused Node tests passed. One existing size warning for remote-chat.mjs, zero other warnings.
- TestUsageTokenMatrixBrowser passed in isolated Chromium. Compared `telemetry-reset-applied-refresh.png`, `telemetry-reset-replacement.png` and `telemetry-reset-missing.png` against the Approved Visual Contract (4672) in `261215-feat-telemetry-custom-range-reset-window-and-heatmap-filters` — match. The Gemini result retained 2,000 tokens across refresh, changed to 1,000 on selection and stayed at 1,000 after the live clock disappeared. The closed control truncates long labels, with the full time available in its title and menu. No live daemon swap or unfiltered browser sweep.
- Independent code-review-lite and performance reviews of `c5970c728b..9cb34ed35c` were clean across all 24 files. S26-M1 through S26-M9 remain outside this ticket.

#### Removed testwait baseline entries

Each line identifies the file under `internal/mcp/`, test, expression and occurrence number. The 22 removals in `5c85aa8908` count toward `261214-refactor-legacy-go-testwait-baseline-burndown`. No rows were added.

Removed from `internal-mcp-01.tsv`

- `dashboard_inbox_test.go` · `TestDashboardInboxDrainNudgesOnlyAfterClaiming` · `time.Sleep(100 * time.Millisecond)` · `1`
- `dashboard_inbox_test.go` · `TestDashboardInboxDrainNudgesOnlyAfterClaiming` · `time.Sleep(250 * time.Millisecond)` · `1`
- `server_exec_hosted_unix_test.go` · `TestHostedExecDetachedProcessIsOutsideTheGuarantee` · `time.Sleep(300 * time.Millisecond)` · `1`
- `whiteboard_retirement_test.go` · `TestWhiteboardStoresTrySweepDirSerializesAdmission` · `time.After(100 * time.Millisecond)` · `1`
- `worktree_hooks_test.go` · `TestWorktreeHookHelperProcess` · `time.Sleep(30 * time.Second)` · `1`

Removed from `internal-mcp-2612-01.tsv`

- `intake_order_test.go` · `TestSummaryIngressTracksAbandonedLegacyAndActualDeferredWrite` · `time.After(2 * time.Second)` · `1`
- `whiteboard_nudges_test.go` · `TestWhiteboardNudgePreciseTimerAndPokeWithoutPages` · `time.After(5 * time.Second)` · `1`
- `whiteboard_nudges_test.go` · `TestWhiteboardNudgePreciseTimerAndPokeWithoutPages` · `time.After(5 * time.Second)` · `2`
- `whiteboard_retirement_test.go` · `TestWhiteboardRetirementDrainOrderingAndDedup` · `context.WithDeadline(context.Background(), wstestutil.Deadline(t, 10*time.Second))` · `1`
- `whiteboard_retirement_test.go` · `TestWhiteboardRetirementDrainOrderingAndDedup` · `wstestutil.Deadline(t, 10*time.Second)` · `1`
- `whiteboard_retirement_test.go` · `TestWhiteboardStoresTrySweepDirSerializesAdmission` · `time.After(5 * time.Second)` · `1`
- `worktree_acquire_concurrent_test.go` · `TestWorktreeAcquireConcurrentProcesses` · `context.WithTimeout(context.Background(), time.Second)` · `1`
- `worktree_acquire_concurrent_test.go` · `TestWorktreeAcquireLockTimeoutAndCancellation` · `context.WithTimeout(context.Background(), 100*time.Millisecond)` · `1`
- `worktree_acquire_concurrent_test.go` · `TestWorktreeAcquireProcessHelper` · `context.WithTimeout(context.Background(), 20*time.Second)` · `1`
- `worktree_acquire_lock_test.go` · `TestWorktreeAcquireScanReleasesRepoTransactionAndSerializesClaims` · `context.WithDeadline(ctx, wstestutil.Deadline(t, 5*time.Second))` · `1`
- `worktree_acquire_lock_test.go` · `TestWorktreeAcquireScanReleasesRepoTransactionAndSerializesClaims` · `wstestutil.Deadline(t, 5*time.Second)` · `1`
- `worktree_acquire_safety_test.go` · `TestWorktreeAcquireGateHook` · `context.WithTimeout(context.Background(), 15*time.Second)` · `1`
- `worktree_identity_invalidation_test.go` · `TestWorktreeMutationInvalidatesIdentityAndParallelAliases` · `context.WithTimeout(context.Background(), 30*time.Second)` · `1`
- `worktree_list_parallel_test.go` · `TestWorktreeListHandlerPropagatesContext` · `context.WithDeadline(context.Background(), time.Unix(1, 0))` · `1`
- `worktree_release_lock_test.go` · `TestWorktreeReleaseContentionBeforeGitDiscovery` · `context.WithTimeout(context.Background(), wstestutil.Deadline(t, time.Second).Sub(time.Now()))` · `1`
- `worktree_release_lock_test.go` · `TestWorktreeReleaseContentionBeforeGitDiscovery` · `wstestutil.Deadline(t, time.Second)` · `1`
- `worktree_trash_test.go` · `TestPoolTrashSweep` · `time.After(30 * time.Second)` · `1`
