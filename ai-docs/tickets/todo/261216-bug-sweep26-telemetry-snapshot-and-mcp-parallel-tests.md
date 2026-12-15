---
title: 스윕 26 수선 — 텔레메트리 리셋 스냅샷·계정 전환 일관성 및 MCP 병렬 테스트 대기 기준선·격리
related:
  261215-feat-telemetry-custom-range-reset-window-and-heatmap-filters: follow-up (repairs S26-I1 and S26-I2 from Immediate Sweep 26)
  261214-refactor-mcp-short-test-diet-and-parallelism: follow-up (repairs S26-I3 and S26-I4 from Immediate Sweep 26)
  261214-refactor-legacy-go-testwait-baseline-burndown: coordinate removed testwait-baseline rows from S26-I3
---

# Fix Immediate Sweep 26 Telemetry Reset/Slot Races and MCP Parallel Test Isolation

## Background

Immediate Sweep 26 (`68f63cf8d8e91ea1554f7a26a26dcc51ff62ae9a..edffbb4764426b4c0d396ccc359c6460a03a31a1`, findings artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@4798766c/review-paths/fd608568-01-findings.md`) passed all 7 declared suite commands on the first run with zero Critical findings and surfaced four bounded Important findings introduced by `261215-feat-telemetry-custom-range-reset-window-and-heatmap-filters` (`cc4e3d0deb4d`) and `261214-refactor-mcp-short-test-diet-and-parallelism` (`55eaa9e98c1f`):

1. **`S26-I1` — Selected reset clock changes under an applied interval (`agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js:466-475, 504-519, 605, 635-644, 696-699`):**
   - Decisions `(4650)` and `(4651)` require exact five-hour results for the selected reset, slot, and family with explicit user selection (no automatic query on refresh).
   - Because the reset option key at lines `466-475` tracks only `(slot, group)`, applying an exact `5H reset` choice (such as AgY Gemini at timestamp `T1`) and then receiving a `/rail/usage?history=1` refresh with a later reset timestamp `T2` rebuilds the menu and silently displays/selects `T2` while the rendered table, totals, and status still show the `T1` interval. Selecting that already-selected option again does not fire a native `change` event. Similarly, a refresh with a missing reset can relabel the currently active applied result as unavailable.

2. **`S26-I2` — Quota and slot identities can come from different accounts (`agents-plugin-tool/internal/wsdashboard/plan_usage.go:367-412, 1236, 1255`, `plan_usage_token_matrix.go:616-622`, `plan_usage_telemetry_slots.go:98-123, 169-182`):**
   - Decisions `(4651)`, `(4652)`, and `(4663)` require each reset clock and unified Codex/Werk account identity to match the active slot.
   - History snapshots `entries` at `plan_usage.go:1236`, builds other views, and then calls `tokenMatrixView` at `1255`. If `invalidateSlots` (`367-412`) switches the active account (Codex/Werk or independent AgY) in that window, the slot projection attributes outgoing account A's Werk union and reset clock to incoming account B, hides the separate Werk option, and offers an invalid reset. The generation check at `plan_usage_telemetry_slots.go:169-182` covers only the exact telemetry query, not history.

3. **`S26-I3` — Parallelized tests retain timing-dependent baseline waits (22 sites across 16 modified functions in 13 files under `agents-plugin-tool/internal/mcp/`):**
   - Decision `(4255)` of `261214-refactor-mcp-short-test-diet-and-parallelism`, `rule.unified-test-wait-criteria`, and `ai-docs/manuals/testing.md:7` explicitly require migrating baseline-bearing test functions when edited and deleting their rows from `internal-mcp-01.tsv` / `internal-mcp-2612-01.tsv`.
   - Adding `t.Parallel()` increases scheduling contention while leaving fixed windows (`250ms` absence checks, `2s` deferred-write waits, etc.) across 22 retained baseline entries in 16 modified functions:
     - `dashboard_inbox_test.go:383, 389` — `TestDashboardInboxDrainNudgesOnlyAfterClaiming`
     - `intake_order_test.go:60` — `TestSummaryIngressTracksAbandonedLegacyAndActualDeferredWrite`
     - `server_exec_hosted_unix_test.go:125` — `TestHostedExecDetachedProcessIsOutsideTheGuarantee` (and check modified Unix Python fixture per `testing.md:7`)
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
  - Preserve zero-disk-I/O RAM-only `/rail/usage?history=1` behavior (`performance.md`, `(4654)`).
  - Add a controlled concurrency regression test covering account switches between entries capture and slot/matrix projection (both Codex/Werk unified-to-unrelated switch and independent AgY switch), proving incoming account B never inherits outgoing account A's reset clock or Werk union and never hides a separate Werk option.
  - *Rejected:* Guarding only the exact telemetry query endpoint while allowing history to combine entries and active slot identities across different generations.

- **`S26-I3` — Migrate all 22 retained baseline waits across the 16 modified parallelized `internal/mcp` test functions and delete their baseline rows:**
  - Replace all 22 retained raw waits across the 16 listed functions (and verify any modified Unix Python fixture per `ai-docs/manuals/testing.md:7`) with `wstestutil.Wait*` for positive completion, causal barriers (or justified inline `// testwait:allow-negative <reason>` only for irreducible negative/quiescence checks), and fake clocks or `ShortTimeoutContext`/`ShortTimeoutTimer` (`<= 2s`) for deliberate expiry.
  - Delete all 22 corresponding rows from `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/internal-mcp-01.tsv` and `internal-mcp-2612-01.tsv`, and list every removed row in `### Result` so `261214-refactor-legacy-go-testwait-baseline-burndown` stays synchronized.
  - *Rejected:* Retaining baseline rows for newly parallelized functions or adding new baseline rows (forbidden by `(4255)` and `rule.unified-test-wait-criteria`).

- **`S26-I4` — Isolate persistent store shutdown in `TestMailboxRemoteAcceptedDespiteHistoryTransactionFailure`:**
  - Eliminate cross-test closure of sibling fixtures' persistent mailbox stores: either close only the owning fixture's persistent store handle (without expanding production surface unnecessarily) or drop `t.Parallel()` on the process-global shutdown test so it runs sequentially while sibling remote tests stay parallel.
  - Add a regression test proving a sibling fixture remains persistent during the simulated send failure.
  - *Rejected:* Keeping `t.Parallel()` while invoking process-global `wsmailbox.ClosePersistent()` against shared process state.

- **Compatibility Tier — T0 transparent:**
  - Pure internal JS state/dropdown fix, Go in-memory snapshot consistency fix, and Go/JS test isolation & wait-criteria fixes. Zero changes to MCP tool schemas, `/mcp` hello, shared SQLite/ring on-disk schemas (`wsmeta.SchemaVersion = 1` unchanged, `tokenMatrixHourlyRow` unchanged), tracker event shapes, or shipped plugin manifests.

## Constraints

- Applicable manuals from `AGENTS.md` `### Implementation Conventions`:
  - `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
  - `ai-docs/manuals/ws-mcp.md` (declared for `agents-plugin-tool/internal/mcp/`)
  - `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`)
  - `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- Preserve `< 40,960 B` file size budget (`(4660)`) on edited JS/Go files; if `usage-token-view-d.js` approaches the limit, keep changes compact or extract a clean sibling helper with asset parity updated.
- Maintain Go `1.23.0` module compatibility (`agents-plugin-tool/go.mod:3`; no Go 1.24+ APIs such as `t.Context()`), Windows + macOS + Linux test parity (`GOOS=windows GOARCH=amd64 go vet`), and zero `exec.Command("node")` in untagged Go tests.
- Strictly enforce `rule.unified-test-wait-criteria` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestJSTestwaitRatchet` must pass with zero new baseline rows and zero stale rows).
- Follow `policy.exec-locked-discipline` (never pass `lane`; use `ws/exec.shell` for fast narrow checks and `ws/exec.locked` for `-race` / multi-package / frontend build & verify runs).
- Keep minor follow-ups `S26-M1..S26-M9` out of scope (tracked via Sweep 26 ledger follow-up metadata) and keep review focused on practical impact per `pref.lead-cut-codex-edgecase-loops`. Obtain one clean independent `code-review-lite` pass before closing the ticket and reporting `done` + `next: merge`.

## Phases

### Phase 1: Repair Sweep 26 telemetry snapshot/account-switch races (S26-I1, S26-I2) and MCP parallel test waits/isolation (S26-I3, S26-I4)

1. **Track A — Telemetry View D reset snapshot & account-switch consistency (`agents-plugin-tool/internal/wsdashboard/`):**
   - **S26-I1:** Update `assets/usage-token-view-d.js` so reset choice keys and applied snapshot tracking include exact `resetsAt`. Keep the applied `T1` clock selected and consistent with rendered interval/totals/status across refreshes (zero automatic queries), keep any newer `T2` clock as a distinct selectable option that fires a single telemetry query on native `change`, and keep applied `T1` active when live `resetsAt` disappears while disabled/unavailable applies only to live missing choices. Extend `usage-telemetry.test.js` accordingly and preserve `< 40,960 B` file budget.
   - **S26-I2:** Update `plan_usage.go`, `plan_usage_token_matrix.go`, and `plan_usage_telemetry_slots.go` so `/rail/usage?history=1` snapshots `entries` and active slot/account identities (Codex/Werk and independent AgY) atomically from one generation (or validates generation and discards/retries stale projections) while staying strictly zero-disk-I/O RAM-only. Add a controlled account-switch concurrency test proving incoming slot B never inherits outgoing slot A's reset clock or Werk union.

2. **Track B — `internal/mcp` parallel test wait-criteria migration & mailbox store isolation (`agents-plugin-tool/internal/mcp/`, `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/`):**
   - **S26-I3:** Migrate all 22 retained baseline waits across the 16 listed modified functions in the 13 `internal/mcp/*_test.go` files (and verify any modified Unix Python fixture per `testing.md:7`), remove all 22 matching rows from `internal-mcp-01.tsv` and `internal-mcp-2612-01.tsv`, and record every removed row in `### Result`.
   - **S26-I4:** Fix `TestMailboxRemoteAcceptedDespiteHistoryTransactionFailure` in `mailbox_remote_test.go:541-547` so it never closes sibling parallel fixtures' persistent mailbox stores (closing only its own store or running sequentially without `t.Parallel()`), and add a regression test proving a sibling fixture stays persistent during the simulated send failure.

3. **Verification (from `agents-plugin-tool/`):**
   - `gofmt -l` on touched Go files and `git diff --check`.
   - Native and `GOOS=windows GOARCH=amd64` `go vet` across `./internal/wsdashboard/...`, `./internal/mcp/...`, `./internal/wstestutil/...`.
   - `node frontend/build.mjs --install` (if frontend/assets rebuilt), `npm run --prefix frontend verify`, `python3 ../scripts/generate-package-assets.py --check`, and `node --test internal/wsdashboard/usage-telemetry.test.js internal/wsdashboard/usage-token-matrix.test.js`.
   - `go test -race -count=3 ./internal/wsdashboard -run 'TestTelemetry|TestPlanUsage'` (including the new S26-I2 concurrency tests).
   - `go test -race -count=3 ./internal/mcp -run '^(TestDashboardInboxDrainNudgesOnlyAfterClaiming|TestSummaryIngressTracksAbandonedLegacyAndActualDeferredWrite|TestHostedExecDetachedProcessIsOutsideTheGuarantee|TestWhiteboardNudgePreciseTimerAndPokeWithoutPages|TestWhiteboardStoresTrySweepDirSerializesAdmission|TestWhiteboardRetirementDrainOrderingAndDedup|TestWorktreeAcquireProcessHelper|TestWorktreeAcquireConcurrentProcesses|TestWorktreeAcquireLockTimeoutAndCancellation|TestWorktreeAcquireScanReleasesRepoTransactionAndSerializesClaims|TestWorktreeAcquireGateHook|TestWorktreeHookHelperProcess|TestWorktreeMutationInvalidatesIdentityAndParallelAliases|TestWorktreeListHandlerPropagatesContext|TestWorktreeReleaseContentionBeforeGitDiscovery|TestPoolTrashSweep|TestMailboxRemote)'` (using Go 1.23.12 toolchain if Go 1.26 Darwin TSan flakes appear).
   - `go test -count=1 ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards|TestJSTestwaitRatchet)$'`.
   - Obtain one clean independent `code-review-lite` pass on the complete diff before closing the ticket and reporting `done` + `next: merge`.
