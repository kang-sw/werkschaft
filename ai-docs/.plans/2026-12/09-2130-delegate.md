# Plan: Recover From Windows Reserved Device Filenames (`nul`, etc.) in `worktreeHygiene`

## Goal
Fix the Windows dogfood bug where an untracked reserved device filename (e.g., `nul`, `con`, `prn`, `aux`, `com1`–`com9`, `lpt1`–`lpt9`, or trailing dot/space entry) inside a pooled worktree causes `git clean -ffdx` in `worktreeHygiene` (`agents-plugin-tool/internal/mcp/worktree_tools.go:564-574`) to fail, blocking `worktree.release` before dropping the lease and permanently stranding the pooled checkout.

## Compatibility Tier
- **T0 (transparent):** Internal Windows cleanup recovery inside `worktreeHygiene` (which serves `worktree.release`, `worktree.acquire`, provisioning cleanup, and hook quarantine). Zero MCP wire, schema, argument, or on-disk format changes.

## Required Pre-Edit Manuals
Read before editing any Go code:
- `ai-docs/manuals/performance.md` (CRITICAL: target PCs run AhnLab V3 where every file touch/subprocess is expensive — keep **zero extra subprocesses / zero extra file touches on the happy path**!)
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/testing.md`

## Implementation Plan

1. **Inspect existing cleanup path and Windows helpers:**
   - Read `agents-plugin-tool/internal/mcp/worktree_tools.go` around `worktreeHygiene` (`:564-584`), `pathsEqualForOS` (`:320-334`), and `worktree_hooks.go` (`:221-259`, dry-run `git clean -ndx` parsing).
   - Reference existing Windows reserved-name checks (`internal/wsruntimeupdate/unpack.go:55-73`, `internal/wsdashboard/fs_upload_route.go:71-82`) and UNC extended-path logic (`internal/wsdashboard/companion_pack_longpath.go:11-23`) for edge-case completeness — do NOT import `wsruntimeupdate` or `wsdashboard` from `internal/mcp`; add a focused mcp-local helper file (e.g., `internal/mcp/worktree_windows_reserved.go`).

2. **Add Windows reserved-name predicate & ungated `\\?\` extended-path helper (mcp-local):**
   - `isWindowsReservedSegment(seg string) bool`: superset predicate covering:
     - Trailing space or trailing dot (`strings.HasSuffix(seg, " ") || strings.HasSuffix(seg, ".")`) — excluding `.` and `..`.
     - Base name (before first `.`, ASCII case-insensitive): `CON`, `PRN`, `AUX`, `NUL`, `CONIN$`, `CONOUT$`, `COM0`–`COM9`, `LPT0`–`LPT9`, plus `COM`/`LPT` with Unicode superscripts `¹`, `²`, `³`.
   - `hasWindowsReservedSegment(rel string) bool`: splits on `/` and `\` and checks every segment.
   - `toWindowsExtendedPath(absPath string) string`: **ungated** (NOT length-gated at >= 248 chars, because short `...\nul` requires `\\?\`!):
     - Already starting with `\\?\` -> return as-is.
     - UNC path `\\server\share\...` -> `\\?\UNC\server\share\...`.
     - Drive path `C:\...` -> `\\?\C:\...`.
     - Be careful NOT to strip trailing `.` or ` ` on reserved segments while normalizing separators to `\`.

3. **Zero-happy-path-overhead recovery in `worktreeHygiene` (`worktree_tools.go:564-574`):**
   - Keep the happy path **100% unchanged**: run `git -c submodule.recurse=false -c core.longPaths=true reset --hard` and `git -c submodule.recurse=false -c core.longPaths=true clean -ffdx [-e <preserve>...]`. Zero extra subprocesses or file I/O when `git clean` succeeds!
   - When `git clean -ffdx` returns an error AND target OS is Windows (via injectable OS helper like `worktreeCurrentOS`, defaulting to `runtime.GOOS`):
     1. Run `git -c submodule.recurse=false -c core.longPaths=true clean -ffndx -z [-e <preserve>...]` (NUL-terminated dry-run with exact same `-e` preserve flags) to list exact untracked candidates git wants to delete.
     2. Parse each NUL-terminated entry (stripping `Would remove ` prefix if present; note `-z` format with `git clean -ndx -z` — verify exact `git clean -ffndx -z` output format carefully so paths with spaces/special chars parse cleanly!).
     3. For each candidate relative path:
        - Never escape the worktree root (reject `..` or absolute paths).
        - If `hasWindowsReservedSegment(rel)` is true, remove it via injectable `removePath(toWindowsExtendedPath(fullPath))` (`os.RemoveAll` for trailing `/` directories or `os.Remove` falling back to `os.RemoveAll`).
        - If the candidate is an untracked directory (trailing `/`) whose own name is not reserved, walk it (or remove nested reserved-name entries inside it via `\\?\`) so a nested `tmp/nul` inside an untracked directory is also cleaned!
     4. If at least one reserved-name entry was removed (or attempted cleanly), retry the original `git clean -ffdx [-e <preserve>...]` **once**. If retry succeeds, return `nil`! If no reserved-name entries were found or the retry still fails, return the original (or retry) error clearly wrapped.

4. **Unit tests (`internal/mcp/worktree_windows_reserved_test.go` & `worktree_tools_test.go`):**
   - Table-driven tests for `isWindowsReservedSegment` / `hasWindowsReservedSegment` (all reserved device names, case insensitivity, `.txt` extensions, `COM0`/`COM1`/`COM¹`, `LPT9`/`LPT³`, trailing `.` / space, safe lookalikes like `null`, `console`, `com10`, `normal.txt`).
   - Table-driven tests for `toWindowsExtendedPath` (drive paths, UNC paths, already-prefixed `\\?\`, paths with trailing `.`/` `, short `D:\wt\nul`).
   - Dry-run parser tests for `git clean -ffndx -z` output (plain files, directories, spaces, nested reserved names, non-reserved files untouched).
   - `worktreeHygiene` behavioral tests using injectable OS/runner/remover:
     - Happy path on Windows: `git clean -ffdx` succeeds -> **no** dry-run `clean -ffndx`, **no** remover calls (verifying zero overhead!).
     - Failure recovery on Windows: first `git clean -ffdx` fails -> runs `git clean -ffndx -z` with exact `-e` preserve flags -> removes only reserved-name entry using `\\?\` path (leaving non-reserved files to git!) -> retries `git clean -ffdx` once -> succeeds.
     - Failure on Windows with NO reserved-name entries -> returns error without futile retry.
     - Failure on non-Windows (`linux`/`darwin`) -> does NOT run Windows reserved-name sweep, returns original error immediately.
   - Ensure `GOOS=windows go vet ./...` and `GOOS=windows go test -c -o /dev/null ./internal/mcp` both compile cleanly!

## Verification (Remote `w5090` `lite` lane ONLY — NEVER run `go test` locally!)
Use `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with:
```bash
export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH"
export LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
```
Final gate (zero file edits afterward):
1. `go vet ./...` (Linux, in `agents-plugin-tool`)
2. `GOOS=windows go vet ./...` (in `agents-plugin-tool`)
3. `GOOS=windows go test -c -o /dev/null ./internal/mcp` (verify Windows test compilation)
4. `go test -race -count=1 -run 'TestWorktree|TestWindowsReserved|TestHygiene' ./internal/mcp`

## Commit & Reporting Rules
- Work strictly inside `D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment` on branch `impl/develop/fix-windows-reserved-name-worktree-hygiene`.
- Commit the unchanged plan file (`ai-docs/.plans/2026-12/09-2130-delegate.md`) and your changes with `## AI Context` and **NO `Co-Authored-By` trailer**.
- Keep working tree clean; zero file edits after the final gate.
- Report exact commit SHA, summary of implementation + tests, verbatim final gate output, and any `dogfood_surprises:`.
