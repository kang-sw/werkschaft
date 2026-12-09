# Plan: Fix `checkClaudeInit` False Refusal on Re-Adopted Holder Ring Replay Across Daemon Reload

## Problem (Dogfood P0 Observed 2026-12-09 14th Reload)
When the dashboard daemon upgrades across a commit that retires an `mcp__ws__*` tool (e.g., `cd0554f52d` removing `exec.probe` from `ExecWSTools` / `AgentWSTools`):
1. Held Claude workers launched under the predecessor daemon outlive the daemon (`wsdashboard/daemon_runtime.go:426-429`).
2. The new daemon re-adopts those held workers and replays their holder ring (`internal/wsagent/holder.go:371-443`), feeding the pre-reload `system/init` line back into the event mapper (`claude_events.go:77-99`).
3. `checkClaudeInit` (`internal/wsagent/claude.go:612-648`) validates the replayed `system/init` tool list against the **new** daemon's `spec.Profile.WSTools` (which no longer contains `exec.probe`) and aborts the adopted turn with:
   `launch refused: claude reports tools outside the profile: mcp__ws__exec_probe`
   (7 real turns failed across `devenv`, Discussion lead, and `PipelineDevProj` right after the 14th reload, even though fresh turns against the new daemon's HTTP MCP route succeeded cleanly.)

## Required Reading Before Editing
1. `ai-docs/manuals/testing.md` — event-driven synchronization, zero flaky sleeps.
2. `ai-docs/manuals/release-compatibility.md` — T0 compatibility (no wire/on-disk schema break; existing holder rings and registrations remain readable).
3. `ai-docs/manuals/performance.md` — zero extra runtime file I/O or process launches.
4. Exact source sites:
   - `agents-plugin-tool/internal/wsagent/claude.go` (`:561-666`, including `checkClaudeInit` and the existing worktree demotion tolerance precedent at `:572-579`)
   - `agents-plugin-tool/internal/wsagent/claude_events.go` (`:77-99`, `system/init` handling and `feed` signature)
   - `agents-plugin-tool/internal/wsagent/holder.go` (`:178-180,371-443`, ring replay & `skipTo` / re-attach semantics)
   - `agents-plugin-tool/internal/wsagent/worker_rejoin.go` (`:28-65`, rejoin/re-adopt spec construction)
   - Existing tests for `checkClaudeInit`, `claude_events`, and `holder` re-adoption.

## Design Requirements
1. **Preserve 100% strict live enforcement:** Any fresh/live (non-replayed) `system/init` reporting a tool outside `spec.Profile.Tools` / `spec.Profile.WSTools` MUST STILL be refused with `launch refused: claude reports tools outside the profile: ...`.
2. **Tolerate retired `mcp__ws__*` tools on re-adopted holder ring replay:**
   - Trace the exact replay flag / re-adoption path in `holder.go` -> `feed(...)` -> `claude_events.go` -> `checkClaudeInit` (verify carefully whether a re-adopted in-flight turn's `system/init` has `ev.Seq <= h.skipTo` or is replayed during the initial ring replay before live events, and handle the exact re-adoption path cleanly — do NOT assume `skipTo` covers it without checking!).
   - On replayed `system/init` lines from a re-adopted held process (launched under a prior daemon), tolerate stale `mcp__ws__*` tools that are no longer in `spec.Profile.WSTools` (since the daemon's own HTTP MCP server enforces tool availability and no longer dispatches retired tools, while the old process was already validated at launch).
   - Keep builtin/authority tools (e.g., `Bash`, `Edit`, `Write`, non-`ws` MCP servers) strictly validated even on replay so authority boundaries (`read-only` vs `workdir-write`) are never weakened!
   - Keep the change minimal, clean, T0, and well-commented at the site explaining the cross-reload held-worker ring-replay invariant.
3. **Deterministic Unit/Integration Tests** (`ai-docs/manuals/testing.md`):
   - Test 1 (Re-adoption replay): re-adopted held Claude turn replaying a pre-reload `system/init` containing a retired `mcp__ws__exec_probe` succeeds (does NOT fail with `launch refused`).
   - Test 2 (Authority preservation on replay): replayed `system/init` reporting an unauthorized builtin tool (e.g., `Bash` on a `read-only` profile) or unauthorized non-`ws` MCP tool STILL fails with `launch refused: claude reports tools outside the profile: ...`.
   - Test 3 (Strict live enforcement): live (non-replayed) `system/init` reporting `mcp__ws__exec_probe` (or any out-of-profile `mcp__ws__*` tool) STILL fails with `launch refused: claude reports tools outside the profile: mcp__ws__exec_probe`.

## Verification Rules
- **NO local `go test`!** Run ALL Go tests & `go vet` strictly on `w5090` via:
  `ws/exec.locked(profile: "w5090", lane: "parallel", sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow/scripts"], sync_mode: "incremental", cmd: "export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...")`
  (Note: `agents-plugin-wsflow/scripts` is included in `sync_dirs` for `wsagent` tests.)
- Run targeted `-count=1 -v -race ./internal/wsagent/... -run "..."` covering all Claude init, profile check, holder replay, and rejoin tests + new tests; verify `0 FAIL / 0 SKIP` in `-v` output.
- Run `GOOS=windows GOARCH=amd64 go vet ./internal/wsagent/...` on `w5090`.
- Run `gofmt` check and `git diff --check`.

## Commit & Cleanliness Rules
- Delete this temporary plan file (`ai-docs/.plans/2026-12/09-1138-fix-claude-init-replay-stale-tool-tolerance.md`) BEFORE committing; never stage it.
- Commit on branch `impl/develop/fix-claude-init-replay-stale-tool-tolerance` via `ws/git.commit` with **NO `Co-Authored-By` trailer** and no implementer marking (non-Claude worker).
- Do NOT merge, push, or reload the daemon. Report commit SHA, modified files, exact test counts, and any omitted items via `mailbox.send` to `id:eaterybotanicalsnifffreeness`.
