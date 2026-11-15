# Restore wsagent tests to the current user-envelope contract

## Authority and outcome

MAIN assigned one test-only task on 2026-11-15 at 17:08:54 UTC. `internal/wsagent` has reported approximately 128 pre-existing stale user-envelope assertion failures (CSI Phase 1 Result; review follow-up renewal-machine-ambulance). Establish the actual baseline and restore `go test ./internal/wsagent -count=1` to green by updating stale assertions to the current contract. MAIN owns integration.

## Evidence-first scope

- First identify the commit that changed the envelope using Git pickaxe/history and its AI Context. Confirm the intended contract against current production source and recorded rationale before editing tests. Report the full envelope commit SHA and rationale citations.
- Establish the actual before-fix failure count with a bounded isolated full wsagent package run, retaining full output outside the checkout. Distinguish top-level failed tests from subtests; report both when possible and state the counting definition. The historical approximate count is not proof of this baseline.
- Change only stale assertions/fixtures in `agents-plugin-tool/internal/wsagent/*_test.go` as necessary, plus this unchanged plan. No production code changes, test deletion/skips, relaxed behavioral guarantees or global timeout changes. If a failure indicates a real product regression, stop and report source/history/test evidence rather than editing that test. If a test is truly obsolete, list it and preserve it pending MAIN approval.
- EXEC4 is touching CSI Phase 2 tests and EXEC2 runner permission tests. Minimize conflicts by editing only the failing envelope assertions. Do not absorb their work or repair unrelated assertions without proof they share the approved stale-envelope cause.

## Execution safety and verification

- Every Go shell invocation, including nested Go, must explicitly use the absolute owned module cwd `/Users/kang-sw/.ws-worktrees/devenv/corporate-predator-shrug/agents-plugin-tool` and `GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local`, isolated HOME/config/runtime/temp and existing warm caches. Read all applicable conventions, including `ai-docs/manuals/shipped-surface-boundary.md` and `ai-docs/manuals/release-compatibility.md`, before editing their covered paths.
- MAIN explicitly authorizes the full `internal/wsagent` package for this task only. Use `-count=1` and a bounded package timeout appropriate to existing tests; do not run full `internal/mcp`, full `internal/wsdashboard`, `go test ./...`, downloads or provider activity. No Windows host, shared daemon/port 29417, foreign keys/signals, outer-Go kills, Electron, push, swap or merge actions. Isolated test-local fixture processes are permitted under existing ownership discipline; report any unresolved cleanup or real product failure.
- After assertions are corrected, run the full package with `-count=1`, preserve full before/after outputs, and run `git diff --check`. No independent review beyond existing review-track policy is added by this assignment.
- Commit one logical test-only change with AI Context explaining envelope provenance, proof of stale tests, exact verification commands and before/after counts. Return full head SHA, changed paths, source-backed explanation and evidence paths. Keep clean checkout held for MAIN integration; the lead releases it after MAIN's merge report. Do not self-start another task.
