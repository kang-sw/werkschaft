# Plan: Fix `TestBgExecOutputStreamAvoidsPerSampleAuthIO` 1-stat Background-I/O Flake

## Branch & Worktree
- Worktree: `D:\Workspace\Repos\.ws-worktrees\devenv\armed-frostlike-juvenile`
- Branch: `impl/develop/fix-bgexec-auth-io-flake` (do not switch branches)

## Problem
`TestBgExecOutputStreamAvoidsPerSampleAuthIO` (`agents-plugin-tool/internal/wsdashboard/exec_hud_perf_test.go:86-207`) failed intermittently with `1 stat` under full `-race` test runs.
Root cause:
- `secretCacheIO()` (`agents-plugin-tool/internal/wsdashboard/access_secret_cache_test.go:19-34`) sums **all** process-wide `file_io_site:*:read_file` and `:stat` counters.
- That premise holds for `TestAccessGuardServesSecretsFromMemory` (which runs on a bare `Daemon` struct with no background goroutines), as its comment notes ("Fixtures here have no background I/O").
- However, `TestBgExecOutputStreamAvoidsPerSampleAuthIO` runs against a real daemon fixture (`startHUDFixture`) with background goroutines (`index` 30s clock ticker / `registry.go:365,375`, startup `reloadAgentGlobalConfig` / `wsconfig/ram_snapshot.go:165,169`, `convDeltaLoop`, etc.). `f.d.index.Settle()` only joins in-flight index work at call time, so any background `stat` firing during the snapshot window trips `secretCacheIO()`.

## Scope & Required Changes
Authorized files (read `ai-docs/manuals/testing.md` before editing):
1. `agents-plugin-tool/internal/wsdashboard/exec_hud_perf_test.go`
2. (Optional, comment-only if helpful) `agents-plugin-tool/internal/wsdashboard/access_secret_cache_test.go`

Do NOT modify production code unless an actual race/safety defect prevents wiring the existing test seam (and if so, stop and report before editing production code).

Implementation requirements:
1. Inspect `agents-plugin-tool/internal/wsdashboard/exec_hud_perf_test.go`, `agents-plugin-tool/internal/wsdashboard/daemon.go:634-639`, and `agents-plugin-tool/internal/wsdashboard/access.go:135-155`.
2. Reuse the existing per-daemon test seam `d.secretRead func(string) ([]byte, error)` (`daemon.go:637`), which `readSecretFile` (`access.go:142-153,184`) invokes for every auth-secret disk read/revalidation.
3. In `TestBgExecOutputStreamAvoidsPerSampleAuthIO`, install an atomic-counting wrapper on `f.d.secretRead` that delegates to `wsstate.ReadFileCached` (or preserves any prior `f.d.secretRead`) **safely with respect to `-race`** (verify whether any background goroutine or HTTP request can read `f.d.secretRead` concurrently during setup; install it before requests and synchronize properly if needed — e.g. under `f.d.tokenMu` or before server traffic starts).
4. Replace the `secretCacheIO()` delta checks at `exec_hud_perf_test.go:125,132` (4 authenticated JSON snapshot polls) and `:170,187` (SSE connect + 3 follow-up samples) with assertions that the per-daemon `secretRead` atomic counter increased by **0** across each window.
   - Keep the rotated-cookie 401 check (`exec_hud_perf_test.go:194-206`) intact and verify that rotation still triggers a real secret re-read (note caveat: `d.secretRead` overrides the `fresh` branch in `access.go:145-147`, so confirm whether `wsstate.ReadFileCached` picks up the rotated secret file immediately when the test rewrites it on disk — check `mtime`/size/content change behavior in `read_cache.go` and verify the 401 assertion passes reliably under `-race -count=10`!).
5. Keep `secretCacheIO()` untouched for `TestAccessGuardServesSecretsFromMemory` and keep `TestExecHUDRoutesTouchNoFilesBeyondTheRequestGuard` (`fileOps()`) untouched. Optionally clarify the comment at `access_secret_cache_test.go:19-20` that daemon-backed fixtures with background goroutines should count via `d.secretRead` rather than process-wide `secretCacheIO()`.

## Verification (w5090 — NO local `go test` due to AhnLab V3!)
Run all Go verification remotely on `w5090` via `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with:
`export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`
1. Non-race iteration: `go test -v ./internal/wsdashboard -run 'TestBgExecOutputStreamAvoidsPerSampleAuthIO|TestAccessGuardServesSecretsFromMemory|TestExecHUDRoutesTouchNoFilesBeyondTheRequestGuard' -count=5`
2. Final gate (zero edits after this gate!):
   - `go vet ./internal/wsdashboard/...`
   - `GOOS=windows go vet ./internal/wsdashboard/...`
   - `go test -race -count=10 ./internal/wsdashboard -run 'TestBgExecOutputStreamAvoidsPerSampleAuthIO|TestAccessGuardServesSecretsFromMemory|TestExecHUDRoutesTouchNoFilesBeyondTheRequestGuard'`

## Commit & Report
- Commit ONLY the changed test file(s) via `ws/git.commit` on `expected_branch: "impl/develop/fix-bgexec-auth-io-flake"` with `## AI Context` explaining why `d.secretRead` was chosen over process-wide `secretCacheIO()` and prefix-filtering.
- **DO NOT** add any `Co-Authored-By` trailer (non-Claude implementer rule).
- Do NOT leave any untracked files (the plan file under `ai-docs/.plans/` must NOT be committed; clean it up or keep it unstaged as per playbook).
- Report verbatim final-gate test output, commit hash, changed files, and any `dogfood_surprises:`.
