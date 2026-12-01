# Plan: Per-Compaction Ambient Layer for Parallel Worktree Mode

## Context & Goal
Owner dogfood finding (`ambient-worktree-mode-check`, decisions `(70)=a`, `(71)=a`):
`<ws-ambient>` currently appends the full cached ambient block (including the ~48-word parallel worktree directive) to **every** submitted turn (`turnInput`, including mail wakes and nudges). Because parallel worktree mode is a session-level structural rule (like the workflow manual), repeating it on every turn wastes per-turn tokens.

Introduce a clean, reusable, RAM-only **per-compaction ambient layer** in `agents-plugin-tool/internal/wsagent/` (following the same epoch/delta philosophy as `companion_live.go`) and move **parallel worktree mode** into it, while keeping `workflow.lang` and `whiteboard-only` on the per-turn layer.

## Required Manuals
Read before editing:
- `ai-docs/manuals/performance.md` (RAM-only state, zero added file I/O)
- `ai-docs/manuals/release-compatibility.md` (confirm T0 transparent — no persisted store or wire changes)
- `ai-docs/manuals/shipped-surface-boundary.md`

## Implementation Steps

1. **Inspect current ambient, parallel-worktree toggle, and compaction paths:**
   - Read `agents-plugin-tool/internal/wsagent/ambient.go`, `ambient_test.go`, `companion_live.go`, `runner_conv_input.go`, `compaction.go`, and locate where parallel-worktree mode is persisted/toggled and how `wsagent` learns of a toggle.
   - Verify whether parallel-worktree mode changes already trigger an ambient refresh on active conversations (like `workflow.lang` does at `ambient.go:185-197`), and wire refresh on toggle if missing (without adding per-turn disk reads).

2. **Add a clean per-compaction ambient layer on conversation RAM state (`wsagent`):**
   - Separate per-turn ambient directives (`workflow.lang`, `whiteboard-only`, plus existing Companion Brain live context) from per-compaction ambient directives (starting with parallel-worktree mode, structured so future items can opt in cleanly).
   - Maintain per-conversation in-memory tracking of what was last delivered in the current compaction epoch (e.g., `known bool`, `parallelWorktree bool`, reset on session start, daemon restart/resume, and compaction cutover).
   - **Delivery rules for parallel-worktree mode:**
     - **First turn of epoch (start / resume / post-compaction continuation):**
       - If parallel-worktree mode is active: emit the existing `parallelWorktreeAmbient` directive inside `<ws-ambient>` and record `{known: true, active: true}`.
       - If inactive: emit nothing and record `{known: true, active: false}`.
     - **Subsequent turns in the same epoch (ordinary turns, mail wakes, nudges):**
       - If current state == last delivered state: **omit** the parallel-worktree directive completely.
       - If toggled `false -> true`: emit the active directive once and update `{known: true, active: true}`.
       - If toggled `true -> false`: emit an explicit concise deactivation directive once (e.g., `Parallel worktree mode is no longer active for this worktree; normal branch switching in this worktree is permitted again.`) and update `{known: true, active: false}` so the model immediately stops obeying the previous active directive.
   - **Empty ambient guard:** If no per-turn and no per-compaction lines remain for a turn, do not emit an empty `<ws-ambient></ws-ambient>` block.
   - **Compaction boundary:** Reset the per-compaction ambient state BEFORE constructing the compaction continuation prompt (`compaction.go`) so the continuation turn receives the fresh epoch injection once and subsequent turns omit it.
   - **Steer path:** Verify `steerMail` / `appendAmbient` does not redundantly emit parallel-worktree on steers unless appropriate, and preserves existing whiteboard-only/companion behavior.

3. **Add focused unit tests (`agents-plugin-tool/internal/wsagent/ambient_test.go` and compaction tests if applicable):**
   - Active at session start -> Turn 1 includes parallel-worktree directive; Turn 2 (and mail/wake turn) omits parallel-worktree directive while keeping `workflow.lang` / `whiteboard-only` intact.
   - Inactive at session start -> Turn 1 omits it (and if no other ambient items exist, no `<ws-ambient>` tag at all).
   - Mid-session toggle `false -> true` -> next turn injects active directive once; subsequent turn omits it.
   - Mid-session toggle `true -> false` -> next turn injects explicit deactivation directive once; subsequent turn omits it.
   - Compaction cutover -> resets epoch state so compaction continuation re-injects active directive once; next turn omits it again.
   - Config-read caching invariant preserved (zero extra disk reads per turn).

4. **Verification (exclusively on `w5090` — NEVER run `go test` locally):**
   - Run `gofmt -l` / `go vet` / `go test ./internal/wsagent/... ./internal/mcp/... -count=1` (and any touched package) on `w5090` using:
     `bash D:/sys_lock.sh remote w5090 run ambient-per-compact 15 --sync 'D:/Workspace/Repos/.ws-worktrees/devenv/atlantic-refurbish-envoy' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`
   - Commit all changes (including this plan file unchanged) on `impl/develop/ambient-per-compaction-worktree` via `ws/git.commit` with `## AI Context` and **NO `Co-Authored-By` trailer**.
   - Do NOT merge and do NOT release the worktree.
