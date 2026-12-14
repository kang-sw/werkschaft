---
title: "고위험 Go 핫 패키지 및 임의 예산 WaitFor(27건) 통일 대기 이관"
parent: 261214-epic-unified-ci-test-criteria-and-wait-ratchet
blocked-by:
  - 261214-feat-unified-go-test-wait-criteria-and-static-guards
related:
  261214-refactor-legacy-go-testwait-baseline-burndown: subsequent full legacy Go baseline burn-down
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 45bfb169644dcc74
sage-review-completeness-reviewed: 45bfb169644dcc74
completed: 2026-12-15
---

# High-Risk Go Hot-Package and Arbitrary `WaitFor` Migration

## Background

`261214-feat-unified-go-test-wait-criteria-and-static-guards` (`.done`, landed in `661b16c87f`) established the unified `1m` local / `3m` CI `wstestutil` budget and froze existing timer bypasses in `agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/*.tsv`. Known pre-existing flake hotspots remain vulnerable until their grandfathered ad-hoc waits and arbitrary `WaitFor` budgets (`1s` / `2300ms` up to `45s`, plus non-constant `deadline`/`timeout` budgets) are migrated off the baseline.

Forensic evidence from `v0.55.7..develop` and the `testdata/testwait-baseline/*.tsv` freeze identified the highest-risk packages and sites (`280` total targeted baseline rows: `245` owned by `261214-refactor-hot-package-test-wait-migration` + `35` `Phase 2` legacy rows in `cmd/ws-mcp` and `internal/wsagent/ws_managed_compaction_test.go`):
- `cmd/ws-mcp` (`34` `Phase 2` legacy rows in `cmd-ws-mcp-01.tsv` after commit `1c51c0c244` + `210` rows in `cmd-ws-mcp-2612-01.tsv` and `cmd-ws-mcp-2612-02.tsv` = `244` total rows; CI-scaled helpers `waitCompanionUntil` / `waitCompanionUntilDiag` in `cmd/ws-mcp/companion_runtime_test.go#L460-L512` that still poll with `time.Sleep` / `time.NewTimer` and `wstestutil.Deadline(t, timeout)`; `holder_pty_wiring_test.go` [3 rows], `werk_exec_replacement_test.go` [4 rows], `mailbox_heavy_test.go` [5 rows]; note `lock_remote_wave2d_lifecycle_windows_test.go` exists and has `0` baseline rows)
- `internal/wsremote` (`5` rows in `internal-wsremote-2612-01.tsv` across `account_two_host_integration_test.go` [2], `mesh_admit_test.go` [2], and `mesh_engine_durability_test.go` [1]; `mesh_store_test.go` exists, uses fake clock `f.opts.Now`, and has `0` baseline rows)
- `internal/holderhub` (`3` rows in `internal-holderhub-2612-01.tsv` across `exec_recovery_test.go` [1], `hub_test.go` [1], and `isolation_test.go` [1]; `legacy_drain_test.go` already uses `wstestutil.WaitSignal` at `#L58`, `#L66` and has `0` baseline rows)
- Forensic flake sites in `internal/wsagent` (`pooled_compaction_test.go` [1 row], `ws_managed_compaction_test.go` [7 rows: 1 `Phase 2` + 6 `261214-refactor-hot-package-test-wait-migration`], plus `compaction_test.go` [2 rows stamped `261214-refactor-hot-package-test-wait-migration`]; `meta_sqlite_test.go` has `0` baseline rows), `internal/werk/compaction_test.go` (1 row stamped `261214-refactor-hot-package-test-wait-migration`), `internal/mcp` (`lead_delegation_gate_test.go`, `do_budget_capped_readers_test.go`, and `compaction_test.go` currently have `0` baseline rows), `internal/pythonresolve/pythonresolve_test.go` (`0` baseline rows; uses `wstestutil.Deadline(t, 0)` at `#L132`), and `internal/wsconfig/ram_snapshot_windows_test.go` (`0` baseline rows)
- All **27** existing positive-budget `wstestutil.WaitFor(t, >0, ...)` call sites across the module (`internal/wstestutil/testdata/testwait-baseline/*.tsv`, all owned by `261214-refactor-hot-package-test-wait-migration`; `2` additional zero-budget `WaitFor(..., 0, ...)` sites exist in `internal/wsagent/lead_fake_test.go#L79` and `internal/wsagent/acp_recovery_test.go#L618`, `29` non-`wstestutil` `WaitFor` calls total).

## Decisions

- **(3950), (3951), (3952) Targeted Phase 1b hot-package burn-down:**
  - Migrate all **27** positive-budget `wstestutil.WaitFor` call sites and unify the `2` zero-budget `WaitFor(..., 0, ...)` sites (`internal/wsagent/lead_fake_test.go#L79`, `internal/wsagent/acp_recovery_test.go#L618`) onto budgetless `wstestutil.Wait` / `WaitSignal` (or `ShortTimeout*` / fake clock / direct OS wait per `(4029)` where genuinely testing a timeout error path or survival window).
  - Burn down all `testdata/testwait-baseline/*.tsv` entries owned by `261214-refactor-hot-package-test-wait-migration` (`245` rows) plus the `Phase 2` legacy rows in `cmd/ws-mcp` (`34` rows) and `internal/wsagent/ws_managed_compaction_test.go` (`1` row), converting positive waits to `Wait`/`WaitSignal`/`WaitContext`/`WaitDeadline`, negative/quiescence checks to causal barriers or `// testwait:allow-negative`, and intentional timeout-error checks to fake clocks or `ShortTimeout*`.
  - Preserve `(3950)`'s `WS_TEST_WAIT_TIMEOUT` override and invalid-value fail-fast contract across all six migrated packages whose `TestMain` scrubs inherited `WS_*` env vars by adding `"WS_TEST_WAIT_TIMEOUT"` to their allowlists (owned by this ticket to avoid cross-ticket conflicts with `261214-feat-js-ts-playwright-unified-test-timeout-and-guard`): `cmd/ws-mcp/main_test.go` (`scrubInheritedWSEnv`), `internal/wsagent/standin_test.go` (`scrubInheritedWSEnv`), `internal/mcp/server_test.go` (`inheritedWSEnvExemptions`), `internal/holderhub/fixture_env_test.go` (`testControlEnv`), `internal/wsholdergo/fixture_env_test.go` (`testControlEnv`), and `internal/wsdashboard/fixture_env_test.go` (`dashboardTestControlEnv`).
  - Remove every eliminated baseline row so `TestTestwaitRatchet` permanently locks the migrated packages at zero debt.
  - *Rejected:* Leaving hot packages grandfathered until they fail CI again; combining all `wsdashboard`/`wsagent`/`mcp` 442+ legacy rows into this slice (deferred to `261214-refactor-legacy-go-testwait-baseline-burndown` to keep diffs reviewable and low-conflict).
- **(4028) Exact baseline ownership boundary and `Deadline(t, 0)` no-op (announced):**
  - Migrate all `245` baseline rows stamped `owner=261214-refactor-hot-package-test-wait-migration` — including `internal/wsagent/compaction_test.go` (`2` rows) and `internal/werk/compaction_test.go` (`1` row) — plus the `35` `Phase 2` legacy rows in `cmd/ws-mcp` (`34` rows) and `internal/wsagent/ws_managed_compaction_test.go` (`1` row), so closing this ticket leaves zero baseline rows carrying its stem (citation: `261214-feat-unified-go-test-wait-criteria-and-static-guards` Decision `(3959)` assigned `compaction_test.go` to this owner). Leave `internal/wsagent/compaction_test.go`'s `1` pre-existing `Phase 2` row (`internal-wsagent-01.tsv#L42`) owned by `261214-refactor-legacy-go-testwait-baseline-burndown`. Also unify the `2` zero-budget `WaitFor(..., 0, ...)` sites onto `wstestutil.Wait`, and leave `internal/pythonresolve/pythonresolve_test.go#L132` (`wstestutil.Deadline(t, 0)`, `0` baseline rows) untouched as already sanctioned by `(3955)`.
- **(4029) Windows Job breakaway survival window (`windowsHolderJobObserveAlive`, technical):**
  - Replace `wstestutil.WaitFor(t, time.Second, ...)` in `internal/wsholdergo/process_windows_job_test.go#L273` with a direct `windows.WaitForSingleObject(handle, 500)` wait (failing immediately if `err != nil || state != uint32(windows.WAIT_TIMEOUT)`) and remove the then-unused `"time"` import at `#L16`. Direct kernel wait over `// testwait:allow-negative` polling or isolating under `//go:build timing` — natively blocks up to `500ms` while waking immediately on unexpected process exit, removes both the `1s` contention flake and Go polling timers, keeps the unit test in default Windows runs, and satisfies `TestTestwaitRatchet` with zero escape markers.
  - *Rejected:* Keeping a polling loop behind `// testwait:allow-negative` (unnecessary Go timer polling when `WaitForSingleObject` accepts a `500ms` timeout directly); moving the breakaway unit test behind `//go:build timing` (drops coverage from default Windows CI).

## Constraints

- **Compatibility tier: T0** (test-only changes and baseline TSV shrinkage).
- Preserve exact test intent: never silently turn a negative assertion into a 3-minute wait or weaken a real race/deadlock assertion.
- Coordinate rebase order on `internal/wsagent/compaction_test.go` and `internal/wsagent/ws_managed_compaction_test.go` with `ready/` ticket `261214-bug-compaction-checkpoint-timeout-and-ghost-cut` (file-level merge overlap only, no semantic conflict).
- Follow `ai-docs/manuals/testing.md` (event-driven synchronization, `GOMAXPROCS=2` contention verification, Windows `-race`/targeted checks, host-neutral `exec.lock_profiles` per `(3909)=a`).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 261214-feat-unified-go-test-wait-criteria-and-static-guards (2026-12-14, Decisions): "(3959) ... New rows in cmd/ws-mcp, internal/wsremote, internal/holderhub, the forensic flake files ..., and every positive-budget WaitFor row get the hot-package owner" — bearing: constrains
- 261214-epic-unified-ci-test-criteria-and-wait-ratchet (2026-12-14, Cross-Child Decisions): "(3951) Full Go AST timer-surface ratchet + 3-class wait taxonomy & explicit escape hatches" — bearing: constrains
- 261214-refactor-legacy-go-testwait-baseline-burndown (2026-12-14, Decisions): "(3950), (3951), (3952) Bounded package-wave burn-down of remaining Go baseline debt" — bearing: supports
- 3accc4bcce (2026-12-14, commit): "Kept the legacy time.Sleep(15*time.Millisecond) inside waitCompanionUntil so internal/wstestutil TestTestwaitRatchet baseline remains untouched (2-file hotfix constraint)..." — bearing: supports
- 0127767c02 (2026-12-14, commit): "Surgical test-only hotfix for v0.55.8 CI Run 3 Windows timeout F1 (TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement, Core holder cold-start ~35s exceeding unscaled 10s waits)." — bearing: constrains
- c44aa65da0 (2026-12-14, commit): "waitWSCompact and its other callers (and the testwait baseline TSV) are deliberately untouched to keep cherry-pick scope minimal for release/0.55.8." — bearing: supports
- f52c4ffb70 (2026-12-14, commit): "This positive-budget Deadline site is intentionally frozen into the testwait baseline by the scanner expansion; proper migration (fake clock or ShortTimeout) belongs to the legacy burndown child." — bearing: supports
- 5c08b09853 (2026-12-13, commit): "Wait only for cleanup_pending survivors through the synchronized existing exit-event sink with CI-scaled, deadline-clamped WaitFor, then assert a final fenced stop has no survivors." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | cmd/ws-mcp/*.go (244 rows + main_test.go), internal/wsremote/*.go (5 rows), internal/holderhub/*.go (3 rows + fixture_env_test.go), internal/wsagent/*.go (15 rows + standin_test.go), internal/mcp/server_test.go, internal/wsholdergo/fixture_env_test.go, internal/wsdashboard/fixture_env_test.go, internal/werk/compaction_test.go, non-hotspot WaitFor files, testwait-baseline/*.tsv |
| scope.surface | internal | test files and internal/wstestutil/testdata/testwait-baseline/*.tsv only; no production API surface |
| scope.new_public_symbol | no | no new exported symbols; consumes existing wstestutil.Wait/WaitSignal/WaitContext/WaitDeadline/ShortTimeout* |
| scope.new_type_contract | no | no new type or signature contracts; T0 test-only migration |
| scope.test_surface | existing | existing *_test.go files across cmd/ws-mcp, internal/wsremote, internal/holderhub, internal/wsagent, and 27 positive-budget WaitFor files plus testwait-baseline/*.tsv |
| complexity.reuse_points | confirmed | wstestutil.Wait, WaitSignal, WaitContext, WaitDeadline, ShortTimeoutContext, ShortTimeoutTimer in internal/wstestutil/wait.go |
| complexity.side_effect_risk | moderate | 280 baseline rows across 14+ Go packages including Windows-only tests, heavy tests, and negative/quiescence waits |
| risk.correctness | moderate | negative/quiescence waits and real-timeout assertions risk weakening or turning into 1m/3m waits if migrated mechanically |
| risk.fit | moderate | cross-package blast radius across cmd/ws-mcp, wsagent, mcp, wsremote, holderhub, and Windows-tagged files |
| risk.test | high | TestTestwaitRatchet fails on any stale TSV row; Windows-only and heavy tests require GOOS=windows checks and GOMAXPROCS=2 contention verification |
| risk.security_or_contract | low | T0 test-only refactor with zero production binary, wire, or store format changes |

## Phases

### Phase 1: Migrate Arbitrary `WaitFor` Call Sites and High-Risk Hot Packages

1. Exempt `"WS_TEST_WAIT_TIMEOUT"` in all six `TestMain` `WS_*` env-scrubbing allowlists (`cmd/ws-mcp/main_test.go`, `internal/wsagent/standin_test.go`, `internal/mcp/server_test.go`, `internal/holderhub/fixture_env_test.go`, `internal/wsholdergo/fixture_env_test.go`, `internal/wsdashboard/fixture_env_test.go`) and add regression coverage confirming `WS_TEST_WAIT_TIMEOUT` survives `TestMain` scrubbing so `(3950)`'s override and invalid-value fail-fast apply to all migrated tests (and Go-invoked Playwright specs).
2. Migrate all **27** existing positive-budget `wstestutil.WaitFor(t, >0, ...)` call sites module-wide and unify the `2` zero-budget `WaitFor(..., 0, ...)` sites (`internal/wsagent/lead_fake_test.go#L79`, `internal/wsagent/acp_recovery_test.go#L618`) onto `wstestutil.Wait` / `WaitSignal` (or `ShortTimeout*` / fake clock where testing timeout errors, and direct `windows.WaitForSingleObject(handle, 500)` + removing unused `"time"` import for `windowsHolderJobObserveAlive` per `(4029)`).
3. Migrate all baseline-tracked waits and ad-hoc polling/timer loops (`waitCompanionUntil` / `waitCompanionUntilDiag` in `cmd/ws-mcp/companion_runtime_test.go`, `time.Now().Add` loops, raw `time.After`/`NewTimer`/`WithTimeout`, positive-budget `Deadline`) across all remaining rows stamped `owner=261214-refactor-hot-package-test-wait-migration` and the target `Phase 2` legacy rows per `(4028)`: `cmd/ws-mcp` (`244` rows, including `35` rows across `7` `//go:build heavy` and `//go:build browser` files), `internal/wsremote` (`5` rows), `internal/holderhub` (`3` rows), `internal/wsagent` (`pooled_compaction_test.go` [1 row], `ws_managed_compaction_test.go` [7 rows], `compaction_test.go` [2 rows owned by this ticket; `internal-wsagent-01.tsv#L42` stays in legacy-burndown]), and `internal/werk/compaction_test.go` (`1` row). Preserve non-positive wait semantics at known intentional-timeout/quiescence hotspots:
   - `internal/holderhub/isolation_test.go#L778` (`InitialScanTimeout` `250ms` intentional hung-Core timeout — pass `250*time.Millisecond` directly rather than `WaitDeadline`).
   - `internal/wsdostate/commit_provenance_test.go#L274,L279` (`300ms` expected `DeadlineExceeded`; `WaitSignal` on `bounded` preserves the assertion).
   - `internal/holderhub/exec_recovery_test.go#L154-L156` (`fakeCoreClock.AfterFunc` delegating to `time.AfterFunc`).
   - `cmd/ws-mcp/companion_runtime_test.go#L517` (`120ms` idle assertion) and `cmd/ws-mcp/mailbox_heavy_test.go#L268` (`150ms` pre-mail settle) — convert to causal barriers/fake clocks or `// testwait:allow-negative <reason>` rather than `1m`/`3m` waits.
   (`internal/pythonresolve/pythonresolve_test.go`, `meta_sqlite_test.go`, `lead_delegation_gate_test.go`, `do_budget_capped_readers_test.go`, `internal/mcp/compaction_test.go`, `ram_snapshot_windows_test.go`, `lock_remote_wave2d_lifecycle_windows_test.go`, `mesh_store_test.go`, and `legacy_drain_test.go` already have `0` baseline rows and stay untouched.)
4. Remove all `280` cleared entries (and empty TSV files) from `internal/wstestutil/testdata/testwait-baseline/*.tsv`, verify zero remaining baseline rows carry `owner=261214-refactor-hot-package-test-wait-migration` (and zero `Phase 2` rows remain in `cmd/ws-mcp` or `internal/wsagent/ws_managed_compaction_test.go`), and verify `TestTestwaitRatchet` fails if any removed pattern is reintroduced.

**Verification:**
- `go test -race -count=1 ./internal/wstestutil/... ./internal/holderhub/... ./internal/wsremote/...`
- Targeted `GOMAXPROCS=2` and `CI=1` stress runs on migrated `cmd/ws-mcp`, `internal/wsagent`, `internal/mcp`, `internal/werk`, and every other package whose `WaitFor` site was migrated (`wsawake`, `wsdashboard`, `wsdostate`, `wsext`, `wsmailbox`, `wstrackerhost`), plus targeted `-tags heavy` runs on migrated `cmd/ws-mcp` heavy tests (`daemon_start_heavy_test.go`, `dashboard_heavy_test.go`, `mailbox_heavy_test.go`, `meta_cleanup_test.go`, `meta_cutover_integration_test.go`, `meta_cutover_recovery_heavy_test.go`).
- `go vet -tags heavy,browser ./cmd/ws-mcp/...` and `GOOS=windows go vet ./...` plus `GOOS=windows go vet -tags heavy,browser ./cmd/ws-mcp/...` (verifying both Windows-only files such as `internal/wsholdergo/process_windows_job_test.go` and the `35` `heavy`/`browser`-tagged `cmd/ws-mcp` rows compile cleanly).
- Verify `WS_TEST_WAIT_TIMEOUT` passthrough / allowlist regression tests pass across all six `TestMain`-scrubbing packages.
- Confirm `grep -rn "261214-refactor-hot-package-test-wait-migration" agents-plugin-tool/internal/wstestutil/testdata/testwait-baseline/` returns zero matches.

### Result (9db1d51d03) - 2026-12-15

**What landed** (7 commits, `2fe23578e1..9db1d51d03`, 126 files changed, T0 test-only + baseline TSV shrinkage with zero production code/binary/wire/store changes):
- `ee88807eae` — Exempted `WS_TEST_WAIT_TIMEOUT` across all 6 `TestMain` `WS_*` env-scrubbing allowlists (`cmd/ws-mcp/main_test.go`, `internal/wsagent/standin_test.go`, `internal/mcp/server_test.go`, `internal/holderhub/fixture_env_test.go`, `internal/wsholdergo/fixture_env_test.go`, `internal/wsdashboard/fixture_env_test.go`) with passthrough regression tests.
- `063a611521` — Migrated 16 non-`wsagent`/non-`ws-mcp` files (+ 4 `holderhub` callers) covering 21 baseline rows across `internal/holderhub`, `internal/wsremote`, `internal/werk`, `internal/mcp`, `internal/wsawake`, `internal/wsdashboard`, `internal/wsdostate`, `internal/wsext`, `internal/wsholdergo`, `internal/wsmailbox`, and `internal/wstrackerhost`, including Decision `(4029)` (`windowsHolderJobObserveAlive` -> direct `windows.WaitForSingleObject(handle, 500)` and removing unused `"time"` import) and preserving intentional-timeout/fake-clock semantics in `holderhub/isolation_test.go`, `holderhub/exec_recovery_test.go`, and `wsdostate/commit_provenance_test.go`; deleted 2 emptied TSVs and trimmed 9.
- `ad6eb4f2ad` — Migrated 9 `internal/wsagent` files covering 15 baseline rows (`pooled_compaction_test.go`, `ws_managed_compaction_test.go`, owned `compaction_test.go` rows, and `WaitFor` sites) plus unified both zero-budget `WaitFor(..., 0, ...)` sites (`lead_fake_test.go`, `acp_recovery_test.go`) onto `wstestutil.Wait`; left `internal-wsagent-01.tsv#L42` (`compaction_test.go` Phase 2 legacy row) untouched per `(4028)`.
- `fcae2df161` — Migrated `cmd/ws-mcp` Wave A (25 files, 67 baseline rows trimmed across `cmd-ws-mcp-01.tsv`, `cmd-ws-mcp-2612-01.tsv`, `cmd-ws-mcp-2612-02.tsv`), including `waitCompanionUntil` / `waitCompanionUntilDiag`, `dashboard_cleanup_test.go`, and `companion_picker_browser_test.go`.
- `768cacef5b` — Migrated `cmd/ws-mcp` Wave B (`exec_*` / `holder_*`: 9 files, 52 baseline rows trimmed).
- `ea1602f0e6` — Migrated `cmd/ws-mcp` Wave C (`lock_*`: 24 files, 63 baseline rows removed; deleted emptied `cmd-ws-mcp-2612-01.tsv`).
- `9db1d51d03` — Migrated `cmd/ws-mcp` Wave D (remaining 17 files including `mailbox_*`, `meta_*`, `parent_watch_windows_test.go`, `user*`, `werk_*`, `worker_notes_wiring_test.go`: 62 baseline rows removed; deleted emptied `cmd-ws-mcp-01.tsv` and `cmd-ws-mcp-2612-02.tsv`).
- Total baseline burn-down: **280 / 280** targeted rows removed (`1468 -> 1188` legacy exceptions in `TestTestwaitRatchet`), 5 emptied TSVs deleted, 11 trimmed, 0 rows remaining for `261214-refactor-hot-package-test-wait-migration`, `cmd/ws-mcp/`, or `ws_managed_compaction_test.go`, and 0 `wstestutil.WaitFor(` calls outside `internal/wstestutil/`.

**Verification** (all run from `agents-plugin-tool/` at `9db1d51d03` with `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT` and host-neutral `ws/exec.locked` where heavy/race):
- Baseline & call-site audits: `grep -rn "261214-refactor-hot-package-test-wait-migration" internal/wstestutil/testdata/testwait-baseline/` -> 0 matches; `cmd/ws-mcp/` -> 0 matches; `ws_managed_compaction_test.go` -> 0 matches; non-`wstestutil` `wstestutil.WaitFor(` -> 0 matches.
- Ratchet & static guards: `-u CI` and `CI=1` `go test -count=1 -short ./internal/wstestutil` PASS (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`); synthetic reintroduction of `time.Sleep(1*time.Millisecond)` in `cmd/ws-mcp/mailbox_sweep_test.go` rejected by `TestTestwaitRatchet` (`1188` exact legacy exceptions), then reverted cleanly.
- Cross-OS vet & compile: `go vet -tags heavy,browser ./cmd/ws-mcp/...`, `GOOS=windows go vet ./...`, `GOOS=windows go vet -tags heavy,browser ./cmd/ws-mcp/...`, `GOOS=windows go test -c -o /dev/null ./internal/wsholdergo`, `GOOS=windows go test -c -o /dev/null ./cmd/ws-mcp`, `GOOS=windows go test -tags heavy -c -o /dev/null ./cmd/ws-mcp`, and `go test -tags browser -c -o /dev/null ./cmd/ws-mcp` — ALL PASS.
- `WS_TEST_WAIT_TIMEOUT` passthrough: `WS_TEST_WAIT_TIMEOUT=7s go test -count=1 -v -run '^Test(ScrubInheritedWSEnv|ControlEnv)PreservesTestWaitTimeout$' ./cmd/ws-mcp ./internal/wsagent ./internal/mcp ./internal/holderhub ./internal/wsholdergo ./internal/wsdashboard` — ALL 6 PASS.
- Race & `GOMAXPROCS=2` / `CI=1` stress suites:
  - `go test -race -count=1 -timeout 20m ./internal/wstestutil/... ./internal/holderhub/... ./internal/wsremote/...` — PASS (`wstestutil` 48.4s, `holderhub` 12.6s, `wsremote` 100.5s).
  - `GOMAXPROCS=2 CI=1 go test -race -count=5` on migrated tests in `./internal/wsagent` (15.9s), `./internal/wsawake` (25.4s), `./internal/werk` (73.2s), `./internal/wsdashboard` (37.0s), `./internal/wsdostate` (18.3s), `./internal/wsext` (180.4s), `./internal/wsmailbox` (172.8s), `./internal/wstrackerhost` (46.9s), and `./internal/mcp` (171.0s) — ALL PASS.
  - `GOMAXPROCS=2 CI=1 go test -race -count=1` on 31 migrated `./cmd/ws-mcp` tests — PASS (102.4s).
- Heavy tests (`-tags heavy`): all 19 migrated `./cmd/ws-mcp` heavy tests across `daemon_start_heavy_test.go`, `dashboard_heavy_test.go`, `mailbox_heavy_test.go`, `meta_cleanup_test.go`, `meta_cutover_integration_test.go`, and `meta_cutover_recovery_heavy_test.go` — PASS (18/19 in `ws/exec.locked` run; `TestMetaCutoverPinnedOldBinaryAgainstFencedState` passed in 43.6s once Homebrew Python 3.10+ was placed ahead of Apple `/usr/bin/python3` 3.9.6 on `PATH` for the pinned historical `b118102ab` Python holder).
- Review: fresh read-only `code-review-lite` over `2fe23578e1..9db1d51d03` returned clean (0 Critical, 0 Important, 0 Minor); `code-review-performance:medium` omitted because the diff is 100% test/baseline files with zero runtime code or assets.

**Decisions:**
- Preserved existing signatures of shared `cmd/ws-mcp` test helpers (`waitCompanionUntil`, `waitCompanionUntilDiag`, `waitUntil`, `(*hostedConn).readLine`, `waitForEndpoint`, `waitExit`, `waitFor`, `waitNotice`, `cleanupHolderGeneration`, `cleanupHolderProcess`, `startPreCutoverHolder`) using ignored `_ time.Duration` parameters where needed to minimize churn across waves.
- Used sanctioned `context.WithDeadline(context.Background(), wstestutil.WaitDeadline(t))` in `t.Cleanup` blocks and tight-polled RPC helpers rather than `wstestutil.WaitContext(t)` to avoid per-poll breadcrumb goroutine / cleanup closure accumulation.
- Replaced multi-stage cleanup ticker/sub-deadline loops (`stopDashboardTestDaemon`, `cleanupHolderProcess`, `meta_cleanup_test.go`) with single `wstestutil.Wait` state machines preserving grace/TERM/KILL escalation; clamped `waitMS < 0` to `0` before `uint32` conversion in `parent_watch_windows_test.go`.
- Used `// testwait:allow-negative` strictly at the 7 irreducible quiescence/handle-open checks (`companion_runtime_test.go`, `composer_exec_test.go` ×2, `dashboard_heavy_test.go`, `meta_cutover_recovery_heavy_test.go`, `parent_watch_windows_test.go` ×2).

