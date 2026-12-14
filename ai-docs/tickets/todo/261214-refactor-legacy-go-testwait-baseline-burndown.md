---
title: "잔여 Go 레거시 testwait 베이스라인(wsdashboard·wsagent·mcp 등) 단계적 소각"
parent: 261214-epic-unified-ci-test-criteria-and-wait-ratchet
blocked-by:
  - 261214-feat-unified-go-test-wait-criteria-and-static-guards
related:
  261214-refactor-hot-package-test-wait-migration: Phase 1b hot-package burn-down completed ahead of this ticket
---

# Remaining Legacy Go `testwait-baseline` Burn-Down

## Background

After `261214-feat-unified-go-test-wait-criteria-and-static-guards` locks down all new Go tests and `261214-refactor-hot-package-test-wait-migration` cleans up `cmd/ws-mcp`, `internal/wsremote`, `internal/holderhub`, and all `WaitFor` arbitrary budgets, the bulk of the legacy Go baseline still sits in three large packages plus a long tail of smaller packages:
- `internal/wsdashboard` (138 original baseline rows + newly frozen timer bypasses)
- `internal/wsagent` (133 original baseline rows + newly frozen timer bypasses)
- `internal/mcp` (58 original baseline rows + newly frozen timer bypasses)
- Remaining smaller packages (`wstrackerhost`, `execjob`, `wsholder`, `werk`, `wsauditstore`, `wstrackerhook`, `wsconfig`, `wsmailbox`, `wsawake`, `wscred`, `wsstate`, `wsconvidx`, `wscron`, `wsledger`, `wslive`, `wsmeta`, `wswhiteboard`).

Burning these down in bounded package waves keeps reviews manageable and avoids merge-conflict collisions with active feature work.

## Decisions

- **(3950), (3951), (3952) Bounded package-wave burn-down of remaining Go baseline debt:**
  - Convert every positive wait to budgetless `wstestutil.Wait` / `WaitSignal` / `WaitContext`, every negative/quiescence check to a causal barrier / fake clock (or `// testwait:allow-negative <reason>` only where infeasible), and every intentional timeout-error test to a fake clock or `wstestutil.ShortTimeout*`.
  - Delete cleared entries (and empty TSV files) from `internal/wstestutil/testdata/testwait-baseline/` in each phase so `TestTestwaitRatchet` locks every reduction permanently.
  - *Rejected:* Combining all ~1,000+ legacy sites into Phase 1 (excessive blast radius and merge conflicts); leaving legacy baseline permanently untouched.

## Constraints

- **Compatibility tier: T0** (test-only refactoring and baseline TSV removal).
- Zero weakening of assertions, zero conversion of negative assertions into multi-minute waits, and full adherence to `ai-docs/manuals/testing.md`.

## Phases

### Phase 1: Burn Down `internal/mcp` and Remaining Small Packages

Migrate all remaining `testwait-baseline` entries in `internal/mcp` and the smaller packages (`wstrackerhost`, `execjob`, `wsholder`, `werk`, `wsauditstore`, `wstrackerhook`, `wsconfig`, `wsmailbox`, `wsawake`, `wscred`, `wsstate`, `wsconvidx`, `wscron`, `wsledger`, `wslive`, `wsmeta`, `wswhiteboard`, `wsdo`, `wsindex`, `wsnote`, `wsext`), deleting their baseline rows.

**Verification:**
- `go test -race -count=1 ./internal/wstestutil/...` + targeted `go test -race -count=1` on every modified package (with `CI=1` and `GOMAXPROCS=2` contention checks).

### Phase 2: Burn Down `internal/wsagent`

Migrate all remaining `testwait-baseline` entries in `internal/wsagent` onto unified `wstestutil` primitives, causal barriers, or `ShortTimeout*` / fake clocks, deleting cleared baseline rows.

**Verification:**
- `go test -race -count=1 ./internal/wstestutil/... ./internal/wsagent/...` (with `CI=1` and `GOMAXPROCS=2` stress on migrated suites) + `GOOS=windows go vet ./internal/wsagent/...`.

### Phase 3: Burn Down `internal/wsdashboard` and Finalize Zero-Legacy Baseline

Migrate all remaining `testwait-baseline` entries in `internal/wsdashboard` (including `testdata` / helper wait loops) onto unified `wstestutil` primitives, causal barriers, or `ShortTimeout*` / fake clocks, and confirm `testdata/testwait-baseline/` contains zero remaining unmigrated legacy rows.

**Verification:**
- `go test -race -count=1 ./internal/wstestutil/... ./internal/wsdashboard/...` + `GOOS=windows go vet ./internal/wsdashboard/...`.
