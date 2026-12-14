---
title: "고위험 Go 핫 패키지 및 임의 예산 WaitFor(29건) 통일 대기 이관"
parent: 261214-epic-unified-ci-test-criteria-and-wait-ratchet
blocked-by:
  - 261214-feat-unified-go-test-wait-criteria-and-static-guards
related:
  261214-refactor-legacy-go-testwait-baseline-burndown: subsequent full legacy Go baseline burn-down
---

# High-Risk Go Hot-Package and Arbitrary `WaitFor` Migration

## Background

Once `261214-feat-unified-go-test-wait-criteria-and-static-guards` establishes the unified `1m` local / `3m` CI `wstestutil` budget and freezes existing timer bypasses in `testdata/testwait-baseline/*.tsv`, known pre-existing flake hotspots remain vulnerable until their grandfathered ad-hoc waits and arbitrary `WaitFor(t, 5s..20s, ...)` budgets are migrated off the baseline.

Forensic evidence from `v0.55.7..develop` identified the highest-risk packages and sites:
- `cmd/ws-mcp` (35 legacy baseline rows + unscaled helpers like `waitCompanionUntil`, `holder_pty_wiring_test.go`, `werk_exec_replacement_test.go`, `lock_remote_wave2d_lifecycle_windows_test.go`, `mailbox_heavy_test.go`)
- `internal/wsremote` (`mesh_store_test.go` and related durability/retry waits)
- `internal/holderhub` (`legacy_drain_test.go`, `hub_test.go`, `exec_recovery_test.go`)
- Recent forensic flake sites in `internal/wsagent` (`pooled_compaction_test.go`, `ws_managed_compaction_test.go`, `meta_sqlite_test.go`), `internal/mcp` (`lead_delegation_gate_test.go`, `do_budget_capped_readers_test.go`, `compaction_test.go`), `internal/pythonresolve`, and `internal/wsconfig` (`ram_snapshot_windows_test.go`)
- All **29** existing explicit-budget `wstestutil.WaitFor(t, budget, ...)` call sites across the module.

## Decisions

- **(3950), (3951), (3952) Targeted Phase 1b hot-package burn-down:**
  - Migrate all 29 explicit-budget `wstestutil.WaitFor` call sites to budgetless `wstestutil.Wait` (or `ShortTimeout*` if genuinely testing a timeout error path).
  - Burn down all `testdata/testwait-baseline/*.tsv` entries (both legacy and newly frozen timer bypasses) for `cmd/ws-mcp`, `internal/wsremote`, `internal/holderhub`, and the specific forensic flake files listed above, converting positive waits to `Wait`/`WaitSignal`/`WaitContext`, negative/quiescence checks to causal barriers or `// testwait:allow-negative`, and intentional timeout-error checks to fake clocks or `ShortTimeout*`.
  - Remove every eliminated baseline row so `TestTestwaitRatchet` permanently locks the migrated packages at zero debt.
  - *Rejected:* Leaving hot packages grandfathered until they fail CI again; combining all `wsdashboard`/`wsagent`/`mcp` 442+ legacy rows into this slice (deferred to `261214-refactor-legacy-go-testwait-baseline-burndown` to keep diffs reviewable and low-conflict).

## Constraints

- **Compatibility tier: T0** (test-only changes and baseline TSV shrinkage).
- Preserve exact test intent: never silently turn a negative assertion into a 3-minute wait or weaken a real race/deadlock assertion.
- Follow `ai-docs/manuals/testing.md` (event-driven synchronization, `GOMAXPROCS=2` contention verification, Windows `-race`/targeted checks).

## Phases

### Phase 1: Migrate Arbitrary `WaitFor` Call Sites and High-Risk Hot Packages

1. Migrate all 29 existing `wstestutil.WaitFor(t, budget, ...)` call sites module-wide to `wstestutil.Wait` (or `ShortTimeout*` / fake clock where testing timeout errors).
2. Migrate all baseline-tracked waits and ad-hoc polling/timer loops (`waitCompanionUntil`, `time.Now().Add` loops, raw `time.After`/`NewTimer`/`WithTimeout`) in `cmd/ws-mcp`, `internal/wsremote`, `internal/holderhub`, and the recent forensic flake files (`pooled_compaction_test.go`, `ws_managed_compaction_test.go`, `meta_sqlite_test.go`, `lead_delegation_gate_test.go`, `do_budget_capped_readers_test.go`, `compaction_test.go`, `pythonresolve_test.go`, `ram_snapshot_windows_test.go`).
3. Remove all cleared entries from `internal/wstestutil/testdata/testwait-baseline/*.tsv` and verify `TestTestwaitRatchet` fails if any removed pattern is reintroduced.

**Verification:**
- `go test -race -count=1 ./internal/wstestutil/... ./internal/holderhub/... ./internal/wsremote/... ./internal/pythonresolve/... ./internal/wsconfig/...`
- Targeted `GOMAXPROCS=2` and `CI=1` stress runs on migrated `cmd/ws-mcp`, `internal/wsagent`, and `internal/mcp` tests plus `GOOS=windows go vet ./...`.
