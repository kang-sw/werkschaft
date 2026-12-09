# Plan: Allow `||` and `&&` Boolean Operators in Read-Only `exec.shell` Parser (All-Segments-Checked)

## Goal
Extend the read-only `exec.shell` parser and re-serializer (`agents-plugin-tool/internal/execjob/readonly_policy.go`) so `||` and `&&` are accepted when **every** command segment passes the existing all-or-nothing read-only allowlist (`checkReadOnlyArgvReach`), preserving the exact operators (`|`, `||`, `&&`) during re-serialization while keeping all unsafe operators (`|&`, `;`, single `&`, newlines, subshells, substitutions, `<`, unauthorized redirections, and empty segments) strictly refused.

## Compatibility Tier
- **T0 (transparent):** Pure read-only parser extension in `internal/execjob/readonly_policy.go`. No MCP schema, wire protocol, or on-disk changes; existing allowed commands keep identical behavior and re-serialized output; existing program allowlist (`readOnlyPrograms`) stays unchanged.

## Required Pre-Edit Manuals
Read before editing any Go code:
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/testing.md`
- `ai-docs/manuals/performance.md`

## Implementation Plan

1. **Inspect current parser, re-serializer, and tests:**
   - Read `agents-plugin-tool/internal/execjob/readonly_policy.go` in full (especially `parseReadOnlyLine`, `flush`, operator handling around lines 333-488, and `ReadOnlyShellLaunchReach` re-serialization around lines 566-629).
   - Read `agents-plugin-tool/internal/execjob/readonly_policy_test.go` and `agents-plugin-tool/internal/mcp/permission_exec_test.go` (around lines 90-140) to understand all existing error-message and re-serialization assertions.

2. **Operator-aware segment representation & parser extension (`readonly_policy.go`):**
   - Extend `segment` (or return a parallel operators slice) to record the exact joining operator (`"|"`, `"||"`, `"&&"`) between consecutive segments.
   - In `parseReadOnlyLine`:
     - Handle `|`:
       - `|&` -> still **REFUSED**!
       - `||` -> flush current word, require non-empty current segment, record `"||"` operator and start next segment (advance past both `|` runes).
       - Single `|` -> existing pipeline behavior, record `"|"` operator.
     - Handle `&` carefully so `2>&1` continues to work while standalone `&&` parses as an operator and single `&` / `&&&` stay **REFUSED**:
       - Only treat `&&` as the boolean operator when NOT inside a `2>&1` redirect token (specifically, if `buf` is empty or flushed before standalone `&&`, check that the next rune is `&` and the rune after is NOT `&`; flush current word, require non-empty current segment, record `"&&"` operator and advance past both `&` runes).
       - Verify edge cases:
         - `cmd 2>&1 && cmd2` -> `2>&1` stays a redirect on segment 1, `&&` joins segment 1 and segment 2.
         - `cmd 2>&1&&cmd2` -> handle cleanly (either flush `2>&1` then parse `&&`, or reject cleanly without ever mis-emitting an unchecked token!).
         - `cmd &`, `cmd & cmd2`, `cmd &&& cmd2`, `&& cmd`, `cmd &&`, `cmd || && cmd2`, `cmd && | cmd2` -> ALL strictly **REFUSED**!
   - In `ReadOnlyShellLaunchReach`:
     - Continue validating EVERY segment with `checkReadOnlyArgvReach` (all-or-nothing: a refused RHS aborts the entire launch before anything runs).
     - Re-serialize using each segment's recorded exact operator (`" | "`, `" || "`, `" && "`) instead of hardcoding `" | "`.
     - Preserve `requestedPrograms` recording across all segments.
   - Do **not** alter `readOnlyPrograms` (keep this change tightly scoped to boolean operator parsing/re-serialization).

3. **Comprehensive unit & MCP integration tests:**
   - In `agents-plugin-tool/internal/execjob/readonly_policy_test.go`:
     - Allowed cases: `git status || git diff`, `git status && git diff`, mixed `git status | head -n 5 || git diff`, mixed with redirects `git status 2>&1 && git diff >/dev/null`, `git status >/dev/null || git status 2>/dev/null`.
     - Exact re-serialization assertions verifying `" || "`, `" && "`, and mixed `" | "` + `" || "` / `" && "` operators are emitted accurately (not flattened to `" | "`).
     - Refusal cases:
       - Mutating RHS/LHS: `git status || touch x`, `git status && touch x`, `touch x || git status`
       - Malformed / empty segments: `|| git status`, `git status ||`, `&& git status`, `git status &&`, `git status || && git diff`, `git status && | git diff`, `git status | || git diff`
       - Unsafe operators still refused: `git status &`, `git status & git diff`, `git status &&& git diff`, `git status |& head`, `git status ; git diff`
   - In `agents-plugin-tool/internal/mcp/permission_exec_test.go`:
     - Add read-only `exec.shell` integration cases mirroring existing `|` / `;` tests: allow `||`/`&&` with read-only RHS and refuse `||`/`&&` with mutating RHS.

## Verification (Remote `w5090` `lite` lane ONLY — NEVER run `go test` locally!)
Use `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with:
```bash
export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH"
export LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
```
Final gate (zero file edits afterward):
1. `go vet ./...` (Linux, in `agents-plugin-tool`)
2. `GOOS=windows go vet ./...` (in `agents-plugin-tool`)
3. `go test -race -count=1 ./internal/execjob/...`
4. `go test -race -count=1 -run 'TestPermission|TestReadOnly|TestExecShell' ./internal/mcp`

## Commit & Reporting Rules
- Work strictly inside `D:\Workspace\Repos\.ws-worktrees\devenv\ascend-exhaust-enactment` on branch `impl/develop/fix-readonly-exec-shell-boolean-operators`.
- Commit the unchanged plan file (`ai-docs/.plans/2026-12/09-2154-delegate.md`) and your changes with `## AI Context` and **NO `Co-Authored-By` trailer**.
- Keep working tree clean; zero file edits after the final gate.
- Report exact commit SHA, summary of parser + re-serializer + tests, verbatim final gate output, and any `dogfood_surprises:`.
