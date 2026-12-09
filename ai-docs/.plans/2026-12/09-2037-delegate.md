# Delegate Assignment: Resolve Merge Conflicts for `daemon-bootup-lazy-restore` (`impl/develop/rust-those-affix`)

## Objective
Merge `develop` at assigned target OID `e13df71d27acfbf1d340e06720f0c1bcdab452a7` into `impl/develop/rust-those-affix` (currently at `54ce9249d3bca289d38cc90f9c43f194cc7d9a36`) in worktree `D:\Workspace\Repos\.ws-worktrees\devenv\atlantic-refurbish-envoy`. Do **not** rebase, do **not** merge into `develop`, and do **not** push.

## Conflict Files (5)
1. `agents-plugin-tool/internal/wsagent/runner_park.go`
2. `agents-plugin-tool/internal/wsagent/runner_startup.go`
3. `agents-plugin-tool/internal/wsdashboard/daemon_start.go`
4. `agents-plugin-tool/internal/wsdashboard/index_persistence.go`
5. `agents-plugin-tool/internal/wsdashboard/index_persistence_test.go`

## Overlap Files to Audit Carefully (11)
1. `agents-plugin-tool/internal/wsagent/dead_binding.go`
2. `agents-plugin-tool/internal/wsagent/runner.go`
3. `agents-plugin-tool/internal/wsagent/runner_closed_cache.go`
4. `agents-plugin-tool/internal/wsagent/runner_conversation.go`
5. `agents-plugin-tool/internal/wsagent/runner_meta.go`
6. `agents-plugin-tool/internal/wsagent/runner_meta_test.go`
7. `agents-plugin-tool/internal/wsagent/runner_operations.go`
8. `agents-plugin-tool/internal/wsdashboard/daemon_runtime.go`
9. `agents-plugin-tool/internal/wsdashboard/index.go`
10. `agents-plugin-tool/internal/wsdashboard/page_reader.go`
11. `agents-plugin-tool/internal/wsgit/worktree_released.go`

## Semantic Preservation Requirements
Preserve **both**:
1. **All `daemon-bootup-lazy-restore` changes on `impl/develop/rust-those-affix` (`c38c46cab..54ce9249d`):**
   - Retired-Pi startup archive removal (`retired_skipped` counter).
   - Parked slot provenance repair deferred to unpark; lazy holder path resolution with cleaned raw path fallback.
   - Lightweight rows clearing `DirIdentity` (no schema change, T0).
   - Private `OnHydrated` hook (no public event, no `Rev` bump for unchanged rows).
   - Daemon-only background hydration pacing (`gap = clamp(3 * measured read time, 10ms, 1s)`, explicit demand skips gap).
   - `PeekSession` for metadata-only callers; `Session` promotes pending rows only after `Loaded` and while the worker runs.
   - `sse.go` demand hydration + existing 503 on error; `Settle` before zero-I/O measurements.
   - All counters, startup/index ratchet tests, and 5,000-row cold-hydration fixture tests.
2. **All `develop @ e13df71d27acfbf1d340e06720f0c1bcdab452a7` changes landed since `c38c46cab`:**
   - `worktree-acquire-lock-split` (`3423ac9cfb`), `werkschaft-native-auto-permission` (`83aefb6346`), `fix-claude-disallowed-redundant-tools` (`cab0cd2403`), `Playbook Diet Branch 2` (`401b6f44a1`), and all other `develop` commits.

## Required Verification (w5090 ONLY — NO local `go test`)
Run on `w5090` via `ws/exec.locked(profile: "w5090", lane: "parallel", priority: "user", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with `export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`:
1. `cd agents-plugin-tool && go vet ./... && GOOS=windows GOARCH=amd64 go vet ./...` (must exit 0, 0 warnings).
2. `cd agents-plugin-tool && go test -race -count=1 -v ./internal/wsgit/ ./internal/wsagent/ ./internal/wsdashboard/` — verify 0 DATA RACE and 0 FAIL across all `wsgit`, `wsagent`, and `wsdashboard` Go tests (note: if `TestCodexModelProbeTimeout` flakes, verify whether it is the known pre-existing flake on `e13df71d27`, and note any pre-existing `wsdashboard` browser/frontend tests that need `node frontend/build.mjs --install` or omit only if unrelated; better yet run `node frontend/build.mjs --install` in the same w5090 job with `WS_PLAYWRIGHT_MODULE=$HOME/ws-build/devenv-playwright/node_modules/playwright PLAYWRIGHT_BROWSERS_PATH=$HOME/.cache/ms-playwright` if any browser test runs). Also run `go test -race -count=1 -v ./cmd/ws-mcp/ -run 'TestDaemon|TestStart|TestStartup|TestIndex|TestHydrat|TestPark|TestRestore'`.
3. Verify `git -c merge.directoryRenames=false merge-tree --write-tree e13df71d27acfbf1d340e06720f0c1bcdab452a7 HEAD` exits 0 and matches `git rev-parse HEAD^{tree}`.

## Completion Requirements
- Commit the merge resolution on `impl/develop/rust-those-affix` with `## AI Context` and **NO `Co-Authored-By` trailer**.
- Delete this plan file (`ai-docs/.plans/2026-12/09-2037-delegate.md`) before reporting so the worktree is clean.
- Report repaired tip OID, observed `develop` OID if moved, resolved conflicts/overlaps summary, exact verification counts (PASS/FAIL/SKIP/warnings), and any `dogfood_surprises`.
