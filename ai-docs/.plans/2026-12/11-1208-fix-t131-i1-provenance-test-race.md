# Fix T131-I1: Keep SQLite Lock Held Across In-Flight Assertion in `commit_provenance_test.go`

## Objective
Fix release-gate Sweep #131 Important test finding `T131-I1` in `agents-plugin-tool/internal/wsdostate/commit_provenance_test.go`.

## Finding Summary (T131-I1)
- File: `agents-plugin-tool/internal/wsdostate/commit_provenance_test.go:452` (added in `1b28cf2e60`)
- Symptom: Subtest `concurrent_ordinary_open_uses_wait_budget` calls `boundedProvenanceCall`, which runs `defer release()` (around line 128). Because `release()` runs when `boundedProvenanceCall` returns, the SQLite writer lock is already released before line 452 checks that the ordinary `GetOrOpen` is still in flight.
- Risk: Under CI or `-race` load, the ordinary `GetOrOpen` can retry and finish before line 452 runs, spuriously failing with `"ordinary open should remain in flight"`, violating the event-driven test rule in `ai-docs/manuals/testing.md`.

## Authorized Scope & Constraints
- Read `ai-docs/manuals/testing.md` first before editing.
- Edit ONLY `agents-plugin-tool/internal/wsdostate/commit_provenance_test.go`. Do NOT modify production code (`commit_provenance.go`, `registry.go`, etc.) — all production code already cleared Sweep #131.
- Ensure the SQLite writer lock remains held across the assertion that ordinary `GetOrOpen` is still in flight, and is released explicitly right after that assertion (with a safe `defer`/cleanup guard so an early `t.Fatalf` never leaks the lock, while avoiding double-release issues if `release` is not idempotent — check `release`'s implementation).
- Check whether any other subtest using `boundedProvenanceCall` has a similar premature-release race; fix only if present in `commit_provenance_test.go`.
- Never pass `lane` to `ws/exec.locked`.

## Verification
From `agents-plugin-tool/`:
1. Targeted repetition: `go test -race -count=10 -run TestCommitProvenance ./internal/wsdostate` (narrow `-run` via `ws/exec.shell` or `ws/exec.run`).
2. Full package race test: `go test -race -count=1 ./internal/wsdostate` (via `ws/exec.locked`).
3. Confirm `ws/exec.list` has zero running jobs before finishing.

## Commit & Return
- Remove this plan file (`ai-docs/.plans/2026-12/11-1208-fix-t131-i1-provenance-test-race.md`) before committing so the worktree is clean.
- Commit ONLY `agents-plugin-tool/internal/wsdostate/commit_provenance_test.go` on `impl/develop/fix-t131-i1-provenance-test-race` using `ws/git.commit` with `expected_branch: "impl/develop/fix-t131-i1-provenance-test-race"` and clear `ai_context`.
- Return commit SHA, exact diff summary, and verification output.
