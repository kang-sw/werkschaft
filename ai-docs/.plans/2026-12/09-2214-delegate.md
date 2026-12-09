# Plan: Fix `TestLockBootstrapOutputAndCancellation` Cleanup Data Race and `wsxmlcmd` `-race` Absolute 100ms Timing Assertions

## Goal
Fix two pre-existing test reliability issues discovered during dogfooding (pure test-only T0 change; zero production behavior change):

1. **`TestLockBootstrapOutputAndCancellation` cleanup data race** (`agents-plugin-tool/cmd/ws-mcp/lock_remote_bootstrap_extra_test.go:48-64`):
   - **Root cause:** `defer r.Close()` (`:54`) and `defer w.Close()` (`:55`) run *before* `t.Cleanup(func() { cancel(); w.Close() })` (`:59`) on any test exit or `t.Fatalf` (`runtime.Goexit`), closing `cmd.Stdin` (`r`) concurrently with the spawned goroutine executing `lockBootstrapOutput(cmd)` -> `cmd.Run()` (`lock_remote_bootstrap.go:389`). Furthermore, `t.Cleanup` never joins the spawned goroutine before `t.TempDir()` removes the directory, violating `ai-docs/manuals/testing.md` ("Register release/cancel cleanup before a wait can fail, then join spawned work before removing its stores or temporary directory").
   - **Required fix:**
     - Read `agents-plugin-tool/cmd/ws-mcp/lock_remote_bootstrap_extra_test.go` and `ai-docs/manuals/testing.md`.
     - Remove `defer r.Close()` and `defer w.Close()`.
     - Ensure `done` is buffered (`make(chan error, 1)`) so the goroutine never blocks on `done <- e` if a wait fails early.
     - Use a completion channel `reaped := make(chan struct{})` closed via `defer close(reaped)` inside the goroutine so both normal assertions (`spikeResult` / reading `done`) and `t.Cleanup` safely observe completion without double-reading `done`.
     - Register cleanup *after* `t.TempDir()` (so LIFO runs it before `TempDir` removal) that cancels `ctx`, closes `w`, joins `<-reaped`, and *then* closes `r`. (Also ensure `r` and `w` are closed if anything fails between `os.Pipe()` and launching the goroutine.)
     - Keep production `lockBootstrapOutput` (`lock_remote_bootstrap.go`) untouched unless a genuine production defect is found (none expected).

2. **`wsxmlcmd` `TestLiteralCodeNearLinearGrowth` & `TestLiteralContextNearLinearGrowth` absolute 100ms wall-clock assertions under `-race`**:
   - **Root cause:** Both `agents-plugin-tool/internal/wsxmlcmd/literal_performance_test.go:233-235` and `agents-plugin-tool/internal/wsxmlcmd/literal_context_performance_test.go:283-285` enforce a Category C absolute wall-clock budget (`bests[2] >= 100*time.Millisecond` at 200KB) even under `-race` and loaded CI hosts, causing false failures when O(N) near-linear scaling (`ratio`/`slack` and `exponent <= 1.5`) still passes.
   - **Required fix:**
     - Read `agents-plugin-tool/internal/wsxmlcmd/literal_performance_test.go`, `agents-plugin-tool/internal/wsxmlcmd/literal_context_performance_test.go`, and `ai-docs/manuals/testing.md` (Category C opt-in `timing` build-tag policy).
     - Add a minimal build-tag pair inside `agents-plugin-tool/internal/wsxmlcmd/`:
       - `literal_budget_timing_test.go` (`//go:build timing && !race`): `const literalAbsoluteBudgetEnabled = true`
       - `literal_budget_notiming_test.go` (`//go:build !timing || race`): `const literalAbsoluteBudgetEnabled = false`
     - Keep both `TestLiteralCodeNearLinearGrowth` and `TestLiteralContextNearLinearGrowth` running in default and `-race` suites so every PR/CI run continues enforcing the scale-invariant O(N) growth checks (`ratio`/`slack` and `exponent <= 1.5`).
     - Gate ONLY the `bests[2] >= 100*time.Millisecond` absolute wall-clock failure check on `literalAbsoluteBudgetEnabled`; when disabled, log the measured 200KB duration via `t.Logf` for observability.
     - Check whether any other test in `agents-plugin-tool/internal/wsxmlcmd/` has a similar absolute wall-clock assertion that fails under `-race` (do not broaden scope beyond `internal/wsxmlcmd` and `lock_remote_bootstrap_extra_test.go`).

## Constraints & Guardrails
- Read `ai-docs/manuals/testing.md` before editing.
- **NEVER run `go test` locally on Windows** (AhnLab V3 rule). Run ALL Go build/vet/test commands remotely on `w5090` via `ws/exec.locked(profile: "w5090", lane: "lite"|"parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with:
  `export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`
- Work strictly inside `D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy` on branch `impl/develop/fix-bootstrap-race-and-wsxmlcmd-timing-budget`.
- Keep this plan file immutable once written.
- **Zero edits after final gate passes.**
- Commit via `ws/git.commit` with `## AI Context` and **NO `Co-Authored-By` trailer** (non-Claude worker rule).

## Final Verification Gate (w5090 `parallel`, zero edits after)
1. `go vet ./cmd/ws-mcp/... ./internal/wsxmlcmd/...`
2. `GOOS=windows go vet ./cmd/ws-mcp/... ./internal/wsxmlcmd/...`
3. `go test -race -count=5 -run TestLockBootstrapOutputAndCancellation ./cmd/ws-mcp`
4. `go test -race -count=1 ./cmd/ws-mcp`
5. `go test -race -count=1 ./internal/wsxmlcmd` (full `wsxmlcmd` under `-race` with NO `-skip`!)
6. `go test -tags timing -count=1 ./internal/wsxmlcmd` (opt-in Category C 100ms absolute wall-clock budget verified passing!)
7. `go test -tags timing -race -count=1 -run 'TestLiteralCodeNearLinearGrowth|TestLiteralContextNearLinearGrowth' ./internal/wsxmlcmd` (verifies `timing && !race` keeps `-race` safe even if `-tags timing` is combined with `-race`)

## Return Format
Report `status: done` (or `blocked`), commit SHA(s), changed files, verbatim final gate output, and any `dogfood_surprises:`.
