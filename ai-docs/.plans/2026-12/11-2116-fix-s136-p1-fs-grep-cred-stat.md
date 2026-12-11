# Plan: Fix Sweep #136 S136-P1 — Amortize and bound native credential stat/scan work across multi-file MCP FS operations

## Source Finding
- Findings artifact: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/cb6dfe3a-01-findings.md`
- Finding ID: `S136-P1` (`agents-plugin-tool/internal/wsdashboard/fs_provider_credentials.go:162-200`)
- Followup ID (for lead merge resolution): `underfoot-shriek-museum`

## Problem Summary
During `fs.grep` / glob over a tree of N files, `CheckOpened` -> `checkOpenedNative` calls `os.Stat` on every native credential base (20+ per home) for EVERY opened candidate file, including ordinary single-link files (the scan flag only gates directory walks). For hardlinked or uncountable-link candidates, it also walks up to 4096 credential entries per file because `remaining := 4096` resets per `CheckOpened` call, leaving no whole-operation bound. The request-local `denySet.identities` memo is bypassed. This causes O(N × bases) extra `os.Stat` calls per search, violating `ai-docs/manuals/performance.md` (bounded identity work, no redundant hot-path file I/O).

## Remediation Constraints (Must Preserve All)
1. **Read `ai-docs/manuals/performance.md` and `ai-docs/manuals/testing.md` before editing.**
2. **Preserve security invariants strictly:**
   - Keep fresh post-open credential identity verification (no cross-request stale TTL cache!).
   - Keep hardlink / symlink / uncountable-link denial for all native credential paths and directories (every existing test in `fs_native_identity_test.go` and `server_fs_native_credential_test.go` must remain passing, including creating a credential file between denySet construction and open, and hardlinks to files inside credential directories).
3. **Amortize and bound per-operation FS work:**
   - Bound/amortize `checkOpenedNative` work across a single operation (`denySet` / search-scoped `FSGuard` / operation-local identity snapshot) so multi-file `fs.grep`/`glob` does NOT run O(N × bases) `os.Stat` calls or unbounded per-file 4096-entry directory walks.
   - Think carefully about single-file `fs.read` vs multi-file `fs.grep`:
     - On a fresh single-file `fs.read`, checking fresh after open ensures credentials created just before `fs.read` are caught; within a single `fs.grep` operation, a per-operation snapshot/memo refreshed once after opening (or lazily on first check / when `Nlink > 1` / uncountable, with a shared operation-wide scan budget and fast skip for ordinary single-link files whose path/dev-ino cannot match) eliminates O(N × bases) repeated stats while still catching fresh files and hardlinks!
     - Even better: check if an ordinary single-link file (`nlink == 1`, verified post-open via `fstat`) whose resolved path is already outside denied bases can EVER match a native credential file unless it's a hardlink (`nlink > 1`) or symlink/rename race — verify carefully how `fs_provider_credentials.go`, `fs_denied.go`, and `server_fs*.go` interact! Make sure a rename/replace race or fresh credential creation on `fs.read` is STILL caught cleanly!
4. **Add a file-op-count regression test for multi-file search:**
   - Per finding S136-P1 remediation constraint: add a regression test proving that searching across many ordinary files (e.g., 50+ files in `fs.grep` or repeated `CheckOpened` on the same operation guard) does NOT scale `os.Stat` / directory-walk calls linearly with `N × bases`, AND that hardlink/uncountable-link credential denial and fresh post-open credential denial still work.

## Target Files (Expected)
- `agents-plugin-tool/internal/wsdashboard/fs_provider_credentials.go`
- `agents-plugin-tool/internal/wsdashboard/fs_native_identity_test.go`
- `agents-plugin-tool/internal/mcp/server_fs*.go` (if per-operation guard wiring is touched)
- `agents-plugin-tool/internal/mcp/server_fs_native_credential_test.go`

## Verification
- Run `go vet ./internal/wsdashboard/... ./internal/mcp/...` and `GOOS=windows go vet ./internal/wsdashboard/... ./internal/mcp/...` (using `ws/exec.shell` or `ws/exec.run`).
- Run targeted `-race` tests on `internal/wsdashboard` and `internal/mcp` covering native credentials, hardlinks, `fs.read`, `fs.grep`, and the new multi-file file-op-count regression test (`ws/exec.locked` for full package `-race` if needed).
- Commit on `impl/develop/fix-s136-p1-fs-grep-cred-stat` with `## AI Context` explaining the amortization + security-invariant preservation, and return report.
