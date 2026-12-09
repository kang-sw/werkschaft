# Plan: Fix 3 Baseline Test Failures / Hangs in `internal/wswhiteboard` + `internal/mcp` + `cmd/ws-mcp`

## Goal
Resolve three known baseline test failures/hangs on Linux (`w5090`) so targeted and package-level verification gates in `internal/wswhiteboard`, `internal/mcp`, and `cmd/ws-mcp` run cleanly without manual `-skip` exclusions:

1. **`TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence`** (`agents-plugin-tool/internal/mcp/whiteboard_acceptance_test.go:13-109`, failing at lines 66-67)
2. **`TestAgentWorkerPlaybookRenderMatchesConnection/hosted`** (`agents-plugin-tool/cmd/ws-mcp/agent_mcp_test.go:51-140`, failing at lines 135-136)
3. **`TestLockRemoteTelemetryStreamUnsupported/missing-command`** (`agents-plugin-tool/cmd/ws-mcp/lock_remote_telemetry_stream_test.go:104-124`, hanging up to the 10-minute default `go test` timeout)

## Compatibility Tier
- **T0 (transparent):** No MCP wire schema, tool argument, `/mcp` hello, or on-disk format changes. Item 1 fixes a production whitespace-trimming regression on single-line inline whiteboard item fields (`wb:why` etc.); items 2 and 3 fix test/harness or worker-render selection bugs without altering cross-version wire contracts.

## Required Pre-Edit Manuals
Read before editing any Go code or tests:
- `ai-docs/manuals/testing.md` (event-driven synchronization, CI-aware bounded waits, `wstestutil.Deadline`, zero AST timer debt)
- `ai-docs/manuals/release-compatibility.md`
- `ai-docs/manuals/performance.md`

## Scope & Implementation Plan

### 1. `TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence` (Production bug + unit test)
- **Root cause (verified by explore):** Commit `4a9df6e7b` added unconditional dedenting to item fields in `agents-plugin-tool/internal/wswhiteboard/store.go:1040-1052` (`readItemFields` calling `dedentXMLMarkdown` at `xml_markdown.go:56-104`). Commit `4847c8d66` restricted panel/reply dedenting to block form so single-line inline spacing (e.g., `<wb:why>  full rationale &amp; text  </wb:why>`) is preserved, but missed item fields.
- **Fix:**
  - Inspect `internal/wswhiteboard/store.go:1040-1052`, `internal/wswhiteboard/xml_markdown.go`, and `git show 4847c8d66` to apply the exact same block-form guard cleanly to item fields (`wb:why`, `wb:option`, `wb:recommend`, etc. as appropriate for inline vs multi-line block form).
  - Verify `TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence` in `internal/mcp/whiteboard_acceptance_test.go` passes without modifying its acceptance expectation.
  - Add focused unit test(s) in `internal/wswhiteboard` verifying single-line inline item fields preserve leading/trailing spaces while multi-line block-form item fields still dedent properly.

### 2. `TestAgentWorkerPlaybookRenderMatchesConnection/hosted` (Diagnose exact failure, then fix)
- **Context (from explore):** `agents-plugin-tool/cmd/ws-mcp/agent_mcp_test.go:45-140` asserts `spawn_agent.reasoning_effort` must be absent on hosted worker renders (lines 83, 135-136). Commit `677c3d6b2` split hosted/native text in `agents-plugin-wsflow/rsrc/ticket-reviewer-design/ticket-reviewer-design.md:88-104` and `081ebb2b03` refreshed the hosted expectation. `agent_mcp.go:166-192` forces `render.PlaybookCommands = false` while the fake record reader at `agent_mcp_test.go:45-49` may lack the backend registry used by `internal/mcp/hosted_render.go:77-84`.
- **Steps:**
  - First run `go test -v -count=1 -run TestAgentWorkerPlaybookRenderMatchesConnection ./cmd/ws-mcp` on `w5090` `lite` to capture the exact failing assertion output.
  - Determine whether the production hosted worker render path (`cmd/ws-mcp/agent_mcp.go` / `internal/mcp/hosted_render.go`) is wrongly emitting native wording OR the test fixture (`agent_mcp_test.go`) is incomplete/drifted.
  - Apply the minimal, truthful T0 fix (never weaken a real production invariant by mutating assertions blindly!). Add or keep targeted assertions confirming hosted vs native render wording stays accurate.

### 3. `TestLockRemoteTelemetryStreamUnsupported/missing-command` (Diagnose 10m hang, then fix)
- **Context (from explore):** `agents-plugin-tool/cmd/ws-mcp/lock_remote_telemetry_stream_test.go:104-124` calls `streamRemoteTelemetry(context.Background(), ...)` with no deadline. `lock_remote_telemetry_stream.go:84-169` starts the SSH child and blocks in `receive()` (141-155), with cleanup only in defer (118-137). The fake SSH harness in `lock_remote_controller_test.go:229-231` relays via unbounded `io.Copy`.
- **Steps:**
  - First run `go test -v -count=1 -timeout 20s -run TestLockRemoteTelemetryStreamUnsupported ./cmd/ws-mcp` on `w5090` `lite` to capture the exact goroutine stack dump on hang!
  - Fix the root cause (whether in the fake SSH harness relay close/EOF handling, the test context deadline via `wstestutil.Deadline`, AND/OR production `lock_remote_telemetry_stream.go` if a real process-exit/EOF hang exists in production when the remote command exits with error without closing/flushing).
  - Ensure all subtests of `TestLockRemoteTelemetryStreamUnsupported` complete quickly (sub-second / a few seconds) and deterministically under `-race` with zero leaked goroutines and zero sleeps/AST timer debt (`ai-docs/manuals/testing.md`).

## Verification (Remote `w5090` `lite` lane ONLY — NEVER run `go test` locally!)
Use `ws/exec.locked(profile: "w5090", lane: "lite", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"], sync_mode: "incremental")` with:
```bash
export PATH="$HOME/.local/go/bin:$HOME/sdk/go/bin:$HOME/.local/node/bin:$HOME/.local/bin:$PATH"
export LD_LIBRARY_PATH="$HOME/.local/lib${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
```
Note: If `internal/mcp` or `cmd/ws-mcp` tests require generated embedded package assets, run the repo's documented asset generation step in the same remote job before `go test`.

Final gate (must pass with **zero file edits afterward**):
1. `go vet ./...` (Linux, inside `agents-plugin-tool`)
2. `GOOS=windows go vet ./...` (inside `agents-plugin-tool`)
3. `go test -race -count=1 -timeout 120s ./internal/wswhiteboard/...`
4. `go test -race -count=1 -timeout 120s -run 'TestWhiteboardCommandAcceptanceFirstTextRetryAndSequence|TestWhiteboard' ./internal/mcp`
5. `go test -race -count=1 -timeout 180s -run 'TestAgentWorkerPlaybookRenderMatchesConnection|TestLockRemoteTelemetryStream' ./cmd/ws-mcp`
6. Broader package `-race` pass on `./cmd/ws-mcp` (verify the two previously excluded tests now pass cleanly as part of `./cmd/ws-mcp` without `-skip`!).

## Commit & Reporting Rules
- Work strictly inside `D:\Workspace\Repos\.ws-worktrees\devenv\alabaster-fall-comic` on branch `impl/develop/fix-baseline-mcp-and-wsmcp-test-failures`.
- Commit the unchanged plan file (`ai-docs/.plans/2026-12/09-2113-delegate.md`) and your changes cleanly using `## AI Context` explaining the root causes and rationale.
- **NO `Co-Authored-By` trailer** (non-Claude worker rule).
- Keep working tree clean; zero file edits after the final gate.
- Report exact commit SHA, per-item root cause & fix summary, verbatim final gate output, and any `dogfood_surprises:`.
