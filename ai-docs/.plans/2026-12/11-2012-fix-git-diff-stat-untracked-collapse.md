# Plan: Collapse untracked directories in unscoped `ws/git.diff(mode:"stat")` & fix hint ((3046)=a)

## Outcome
Fix the `ws/git.diff(mode:"stat")` untracked directory enumeration/display explosion and mode-unaware truncation hint per Owner decision `(3046)=a` (T1 display change for unscoped stat / T0 metadata):
1. **Unscoped `stat` (`mode == "stat"`, `len(paths) == 0`, no revision range):**
   - Keep tracked file diff output **first** so tracked changes are never buried by untracked entries.
   - Collapse untracked directories to directory-level summaries without recursively descending into huge untracked directories (e.g., use `git ls-files --others --exclude-standard --directory --no-empty-directory -z` so Git stops at the untracked directory boundary — zero recursive File Access / CPU explosion per `ai-docs/manuals/performance.md`). Render collapsed directories clearly (e.g., `dir/ (untracked directory)` or equivalent concise format matching the existing untracked section style).
   - Bound the displayed untracked section with an explicit entry cap (e.g., 100 entries) and a clear omitted-count summary line (`... and N more untracked entries; pass paths to inspect`) when more entries exist.
2. **Scoped `stat` (`len(paths) > 0`) and `full` / `name_only` / revision-range diffs:**
   - Preserve exact existing individual-file visibility inside untracked directories when `paths` is supplied (`0b1349b3b24`, `git_test.go` directory & specific-file path-filter tests).
   - Preserve revision-range exclusion of worktree untracked files.
   - Keep existing 32 KiB / 40 KiB MCP transport caps intact.
3. **Mode-aware truncation hint (`git_diff.go`):**
   - When output is truncated and `mode == "stat"` is already active, do NOT advise switching to `mode="stat"`; advise narrowing with `paths` (or targeting specific paths). Keep existing `mode="stat"` recommendation for `full` mode.

## Constraints & Manuals
- Read `ai-docs/manuals/performance.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/testing.md`, and `ai-docs/manuals/shipped-surface-boundary.md` before editing.
- File Access is Priority #1: avoid walking untracked directory trees in Go or via recursive `git ls-files` in the unscoped `stat` path.
- Preserve existing `DiffResult` JSON shape (additive/T0 metadata only if needed; no breaking renames).

## Target Files
- `agents-plugin-tool/internal/wsgit/git_diff.go`
- `agents-plugin-tool/internal/wsgit/git_test.go` (and `git_diff_test.go` / `agents-plugin-tool/internal/mcp/server_dispatch_git_worktree*` if any tests assert exact output or truncation hints)

## Verification
- Add focused unit tests covering:
  - Unscoped `stat` collapses untracked directories (no individual nested files dumped) and places tracked diff before untracked summary.
  - Unscoped `stat` caps displayed untracked entries and prints omitted count when exceeding the cap.
  - Scoped `stat` with `paths` (both untracked dir path and specific file inside untracked dir) still exposes individual files.
  - Revision-range `stat` still excludes untracked files.
  - Truncation hint in `mode="stat"` recommends `paths` instead of `mode="stat"`, while `mode="full"` still recommends `mode="stat"`.
- Run `go vet ./internal/wsgit/... ./internal/mcp/...` and `go test -race ./internal/wsgit/...` via `ws/exec.locked` (without `lane`; prepend `export PATH=/opt/homebrew/bin:$PATH` if `go` is not on default PATH), plus targeted MCP git-diff tests if affected.
- Commit cleanly on `impl/develop/fix-git-diff-stat-untracked-collapse` (including this plan file unchanged) and report commit SHA, changed files, test output, and any `dogfood_surprises:`.
