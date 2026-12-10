# Delegate Brief: Reject Missing/Non-String `value` and Unknown Fields in `ws/note.write`

## Context & Problem
During dogfooding, calling `ws/note.write` with a note object that omitted `value` (e.g. using `body` or `text` instead of `value`) succeeded silently and overwrote the existing note's `value` with `""` (data loss).
Root cause: `agents-plugin-tool/internal/mcp/note_tools.go:245` reads `value, _ := obj["value"].(string)` without checking key presence or type, and does not reject unknown keys on each note item.

## Authorized Scope (strictly bounded)
- Edit ONLY:
  - `agents-plugin-tool/internal/mcp/note_tools.go`
  - `agents-plugin-tool/internal/mcp/note_tools_test.go` (or existing note tool test file under `agents-plugin-tool/internal/mcp/`)
- Do NOT edit `toolsot/*.d.ts`, `tools_generated.go`, or golden files (catalog byte budget is intentionally untouched in this change).

## Required Implementation
1. Read `agents-plugin-tool/internal/mcp/note_tools.go` around `noteRecordsArg` and all callers/tests in `internal/mcp`.
2. In `noteRecordsArg`:
   - Reject any unknown key on each note item object (allowed keys: `key`, `value`, `priority`, `expose_to_workers`). Include the offending key name(s) and allowed keys (`key`, `value`, `priority`, `expose_to_workers`) in the returned error message.
   - Require the `"value"` key to be present in each note item object and have type `string` (check `rawVal, ok := obj["value"]` and `value, ok := rawVal.(string)`). Return a clear error naming the item index/key when `"value"` is missing or not a string.
   - Keep explicit `value: ""` allowed if explicitly supplied as a string (unless existing tests require otherwise), so any valid caller passing `value` as a string is unaffected (strictly T0 data-loss bugfix).
3. Add focused unit tests in `agents-plugin-tool/internal/mcp/note_tools_test.go` covering:
   - Missing `value` field fails with validation error and does NOT overwrite an existing note's stored value.
   - Unknown key (e.g. `body` or `text`, with or without `value`) fails with validation error naming the unknown key and does NOT overwrite an existing note's stored value.
   - Non-string `value` (e.g. number or object) fails with validation error.
   - Valid write with `key`, `value`, `priority`, `expose_to_workers` continues to succeed normally.

## Constraints
- Branch: `impl/develop/fix-note-write-value-validation` in `D:\Workspace\Repos\.ws-worktrees\devenv\chief-crying-ascension`.
- Do NOT run routine `go test` locally (AhnLab V3 rule). Run verification on `w5090` via `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool"], sync_mode: "incremental", ...)`.
- Remember `w5090` uses `dash` (`/bin/sh` — never use `set -o pipefail`) and needs `export PATH="$HOME/.local/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH"; export LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`.
- No `Co-Authored-By` trailer (non-Claude worker).
- Delete this temporary plan file (`ai-docs/.plans/2026-12/10-1817-fix-note-write-value-validation.md`) before committing.

## Verification
- `gofmt -l` on modified Go files returns empty.
- On `w5090`: `go vet ./internal/mcp/...` (Linux + `GOOS=windows`) exits 0.
- On `w5090`: `go test -race -count=1 -v ./internal/mcp -run 'TestNote'` passes with 0 failures and 0 skips.
- `git status --short` is clean after commit.

## Return
Commit on `impl/develop/fix-note-write-value-validation` with `## AI Context` and report `status: done`, commit SHA, exact test summary, and any `dogfood_surprises:`.
