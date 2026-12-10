# Plan: Improve `ws/tickets.sage_stamp` Error Message for Missing/Misnamed `reviewer` Field

## Branch & Worktree
- Worktree: `D:\Workspace\Repos\.ws-worktrees\devenv\armed-frostlike-juvenile`
- Branch: `impl/develop/fix-sage-stamp-error-msg` (do not switch branches)

## Problem (Dogfood Surprise `dogfood-sage-stamp-error-msg`)
When a caller invokes `ws/tickets.sage_stamp` with `stage: "combined"` and accidentally passes `"stage": "design"` instead of `"reviewer": "design"` inside a verdict object:
- `parseSageVerdicts` (`agents-plugin-tool/internal/mcp/server_tickets.go:437`) does `v.Reviewer, _ = m["reviewer"].(string)`, silently discarding the missing/non-string key and producing an empty `Reviewer`.
- Downstream, `sageRecordCombined` (`agents-plugin-tool/internal/wsdoc/tickets_sage.go:557`) fails with only `"combined stage requires both design and completeness reviewer verdicts"`, without naming the expected `"reviewer"` key or hinting that `"stage"` was supplied in its place.

## Scope & Required Changes (T0 transparent — refusal message before any write, unchanged schema/args)
Read `ai-docs/manuals/testing.md`, `ai-docs/manuals/ws-mcp.md`, and `ai-docs/manuals/release-compatibility.md` before editing.

Authorized files:
1. `agents-plugin-tool/internal/mcp/server_tickets.go`
2. `agents-plugin-tool/internal/wsdoc/tickets_sage.go`
3. `agents-plugin-tool/internal/mcp/tickets_sage_test.go`
4. (Optional, if adding a `wsdoc` assertion) `agents-plugin-tool/internal/wsdoc/tickets_sage_test.go`

Implementation requirements:
1. Inspect `parseSageVerdicts` (`agents-plugin-tool/internal/mcp/server_tickets.go:422-455`) and all callers/tests (`internal/mcp/tickets_sage_test.go`, `internal/wsdoc/tickets_sage.go:550-565`, `internal/wsdoc/tickets_sage_test.go:1420-1455`) first so we do not break any existing valid caller (for instance, check whether single-stage `design` or `completeness` calls are ever allowed to omit `reviewer` in existing tests!).
   - **Important:** Check `internal/mcp/tickets_sage_test.go` and `internal/wsdoc/tickets_sage_test.go` to see whether single-stage calls (`stage: "design"` or `stage: "completeness"`) pass verdict items with empty/omitted `reviewer`!
   - If existing tests allow omitted `reviewer` on single-stage calls, do NOT break them:
     - When `m["reviewer"]` is absent/empty AND `m["stage"]` is present on a verdict item: return a clear error in `parseSageVerdicts` stating that verdict items use `"reviewer"` (e.g. `"design"` or `"completeness"`), not `"stage"`.
     - If `m["reviewer"]` IS present but not a string, return a clear type error naming `"reviewer"`.
     - If `m["reviewer"]` is absent/empty WITHOUT `"stage"`, check existing tests before deciding whether to reject in `parseSageVerdicts` or keep single-stage compatibility and let `sageRecordCombined` report the clear error!
2. In `sageRecordCombined` (`agents-plugin-tool/internal/wsdoc/tickets_sage.go:557`):
   - Keep the exact substring `"both design and completeness"` (pinned by `internal/mcp/tickets_sage_test.go:558`), and expand the message to name the expected field clearly, e.g.:
     `"combined stage requires both design and completeness reviewer verdicts (each verdict item must set reviewer: \"design\" or \"completeness\")"`
3. Add unit tests in `agents-plugin-tool/internal/mcp/tickets_sage_test.go`:
   - `parseSageVerdicts` with `{"stage": "design", "verdict": "pass"}` (missing `reviewer`, accidental `stage` key) returns an actionable error naming both `reviewer` and `stage`.
   - End-to-end dispatch (`TestServeStdioSageStampDispatch` or new test) with `stage: "combined"` and a verdict using `"stage"` instead of `"reviewer"` (and with missing completeness reviewer) returns the clear `reviewer`-naming message while preserving `"both design and completeness"` when one valid reviewer is missing.

## Verification (w5090 — NO local `go test` due to AhnLab V3!)
Run all Go tests remotely on `w5090` via `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with:
`export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH" LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`
1. Non-race iteration: `go test -v ./internal/mcp ./internal/wsdoc -run 'Sage'`
2. Final gate (zero edits after this gate!):
   - `go vet ./internal/mcp/... ./internal/wsdoc/...`
   - `GOOS=windows go vet ./internal/mcp/... ./internal/wsdoc/...`
   - `go test -race -count=1 ./internal/mcp ./internal/wsdoc -run 'Sage'`

## Commit & Report
- Commit via `ws/git.commit` on `expected_branch: "impl/develop/fix-sage-stamp-error-msg"` with `## AI Context` explaining the T0 refusal-message improvement and preservation of single-stage/existing test contracts.
- **DO NOT** add any `Co-Authored-By` trailer (non-Claude implementer rule).
- Report verbatim final-gate output, commit hash, changed files, and any `dogfood_surprises:`.
