# Plan: Append standard macOS fallback PATH directories (`/opt/homebrew/bin`, `/usr/local/bin`) on `darwin` ((3049)=a)

## Outcome
Prevent macOS `launchd`/GUI-spawned daemons and `ws/exec.*` (`exec.locked`, `exec.shell`, `exec.run`) jobs from failing to find `go`, `node`, `rg`, etc. when inherited `PATH` is minimal (`/usr/bin:/bin:/usr/sbin:/sbin`), per Owner decision `(3049)=a` (T0 transparent):
1. **Fallback-only `PATH` enrichment on `darwin`:**
   - In `agents-plugin-tool/internal/wsdashboard/spawn_launchd_darwin.go` (when constructing `EnvironmentVariables` for the `launchd` daemon plist) AND in `agents-plugin-tool/internal/mcp/process_env.go` (when constructing the server's base subprocess environment `s.environ()` on `darwin`), append `/opt/homebrew/bin` and `/usr/local/bin` to the **end** (lowest precedence, fallback only) of `PATH` ONLY when:
     - Running on `darwin` (`runtime.GOOS == "darwin"` / `_darwin.go` build tag),
     - The directory is not already present in `PATH` (clean/deduped path comparison, e.g. `/opt/homebrew/bin/` matches `/opt/homebrew/bin`), AND
     - The directory exists as a directory on disk.
   - **Never prepend or reorder** existing user `PATH` entries, and never affect non-`darwin` OSes (Linux/Windows stay 100% unchanged).
   - **Performance (`ai-docs/manuals/performance.md`):** File Access is Priority #1 — do NOT re-stat `/opt/homebrew/bin` and `/usr/local/bin` on every `s.environ()` call! Cache the existing-directory check (e.g. `sync.Once`, with an unexported test hook so unit tests can exercise both present and absent directories cleanly without touching real `/opt/homebrew/bin`).
   - Also handle the edge case where `PATH` is absent or empty in the input env cleanly (preserving standard system paths or setting the existing fallback dirs appropriately without leaving a leading `:`).

## Constraints & Manuals
- Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/shipped-surface-boundary.md` before editing.
- Keep cross-OS builds (`GOOS=linux`, `GOOS=windows`) completely clean (no darwin-only symbol leaks).
- Do NOT modify `ws-mcp-launcher.py` (another parallel branch is touching it) and do NOT start, stop, or probe any live daemon or Werkschaft.app.

## Target Files
- `agents-plugin-tool/internal/mcp/process_env.go` (plus a small `_darwin.go` / helper or darwin guard if cleaner) and sibling test file in `internal/mcp/`
- `agents-plugin-tool/internal/wsdashboard/spawn_launchd_darwin.go` and sibling `_darwin_test.go` in `internal/wsdashboard/`

## Verification
- Add focused unit tests covering:
  - Minimal `PATH=/usr/bin:/bin` appends existing `/opt/homebrew/bin` and `/usr/local/bin` at the **end** in order.
  - Existing `/opt/homebrew/bin` (with or without trailing `/`) is NOT duplicated and keeps its original precedence position.
  - Non-existent directories are NOT appended.
  - Empty or missing `PATH` is handled cleanly (no leading colon).
  - `spawn_launchd_darwin.go` plist/env generation includes the enriched fallback `PATH`.
- Run `go vet ./internal/mcp/... ./internal/wsdashboard/...`, `GOOS=windows go vet ./internal/mcp/... ./internal/wsdashboard/...`, and `GOOS=linux go vet ./internal/mcp/... ./internal/wsdashboard/...`.
- Run targeted tests (`go test -race ./internal/mcp -run <TestName>` and `go test -race ./internal/wsdashboard -run <TestName>`, plus `go test -race ./internal/mcp/...` or touched tests via `ws/exec.locked` without `lane`).
- Commit cleanly on `impl/develop/fix-darwin-fallback-path-homebrew` (including this plan file unchanged) and report commit SHA, changed files, verification output, and any `dogfood_surprises:`.
