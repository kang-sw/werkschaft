# Delegate Plan: Fix Baseline-Proven `wsdashboard` Audit Tests and `wsauditstore` `-race` Flake

## Goal
Fix three pre-existing baseline test failures traced to `b426d4985` (segment-level retention activation) strictly on test files, with zero production code regressions:

1. `agents-plugin-tool/internal/wsdashboard/audit_live_test.go` — `TestAuditLiveRingCutAndStaleCursors`
2. `agents-plugin-tool/internal/wsdashboard/audit_test.go` — `TestAuditStartupSweepConsultsTheRegistry`
3. `agents-plugin-tool/internal/wsauditstore/retention_test.go` — `TestControlOnlyRingsAreEvictableAndTombstonesGoLast` (`-race`-only flake)

## Root Causes (Cited Diagnosis)
- **`TestAuditLiveRingCutAndStaleCursors` (`audit_live_test.go:128-142`):** Expects whole-ring deletion, whereas `b426d4985` intentionally changed retention to preserve the newest recovery segment (`internal/wsauditstore/retention_segment.go:28-79`, `retention_policy.go:152-155`), and nil `IsAlive` conservatively protects sessions (`store.go:56-75`, `archive_inventory.go:221-225`). Dashboard stale-cursor HTTP mapping (`audit_routes.go:105-112`) is healthy.
- **`TestAuditStartupSweepConsultsTheRegistry` (`audit_test.go:80-99`):** Expects orphan-directory deletion AND builds a minimal v1 header without `state` (`audit_test.go:80-84`). Under `b426d4985`, expiry is segment-level (preserving newest recovery segment) and retention deliberately fails closed on headers missing `state` (`ring_recover.go:287-295`, `retention_header_cache.go:162-180`). Startup sweep wiring (`audit.go:47-69`, `daemon_runtime.go:268-277`) is healthy.
- **`TestControlOnlyRingsAreEvictableAndTombstonesGoLast` (`retention_test.go:1341`):** Known `-race`-only baseline flake where slow `-race` execution lets idle unload clear the ledger (`store_writer.go:64-68`, `store_evict.go:279-295`) before nonblocking `Recover` runs (`store.go:446-456`, `store.go:472-494`), returning zero.

## Required Changes
- Read `ai-docs/manuals/testing.md` before editing Go tests.
- Keep edits strictly within the three test files above (no production code changes; if you uncover a genuine production defect, stop and report to the lead before expanding scope).
- Migrate `TestAuditLiveRingCutAndStaleCursors` to assert the `b426d4985` segment-level retention contract (and explicit `DeleteSession` where whole-session replacement is intended) while preserving live ring-cut and stale-cursor HTTP behavior coverage.
- Migrate `TestAuditStartupSweepConsultsTheRegistry` to seed valid segment-level fixtures (with `state` in v1 headers and expired older segments alongside the newest recovery segment) for both an active registered session and an unregistered orphan session, verifying that startup sweep expires the orphan's old segments (while keeping its newest recovery segment) and protects the active registered session's old segments.
- Stabilize `TestControlOnlyRingsAreEvictableAndTombstonesGoLast` under `-race` using deterministic clock/sync setup per `ai-docs/manuals/testing.md` without weakening the eviction-order assertions (control-only rings evictable, tombstones evicted last) and without introducing `time.Sleep` or `time.After`.

## Constraints & Guards
- Branch: `impl/develop/fix-audit-baseline-tests` in `/Users/kang-sw/.ws-worktrees/devenv/agent-zesty-refocus`.
- LF-only line endings, every edited file <= 40,960 bytes (check `retention_test.go` size — if already near/over 40,960 bytes, do not grow it unnecessarily or check existing size and keep delta minimal), zero new `time.Sleep` / `time.After`.
- Strip ALL `WS_*` environment variables when running Go tests (`env $(env | awk -F= '/^WS_/{printf "-u %s ", $1}') ...`).
- Required verification:
  1. `go test -race -count=1 ./internal/wsdashboard -run Audit`
  2. `go test -race -count=5 ./internal/wsauditstore -run TestControlOnlyRingsAreEvictableAndTombstonesGoLast`
  3. `GOOS=windows GOARCH=amd64 go vet ./internal/wsdashboard ./internal/wsauditstore`
  4. `GOOS=linux GOARCH=amd64 go vet ./internal/wsdashboard ./internal/wsauditstore`
- Commit via `ws/git.commit` on `expected_branch: "impl/develop/fix-audit-baseline-tests"` with detailed `## AI Context`. Do NOT merge or push. Report commit SHA, files changed, and exact verification outputs.
