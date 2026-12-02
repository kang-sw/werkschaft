# Plan: Background exec popover time layout and relative timestamps

## Scope & Settled Decisions (`(1988)=b`)
Fix the dashboard background-exec popover item layout so row 2 gets full horizontal width and row 1 right side shows relative activity/completion timestamps alongside runtime/exit status:

1. **Running items**:
   - Display on **row 1 right side only**: `[last output/activity relative time, e.g. 1분 전]` + `[elapsed runtime, e.g. 04:47]`.
2. **Recently completed items**:
   - Display on **row 1 right side only**: `[completion relative time, e.g. 1분 전]` + `[exit code, e.g. 0]`.
3. **Row 2 full width**:
   - Decouple the right-hand time/meta block from spanning both rows so row 2 (`[L1]` label + working path) extends cleanly to the right edge without truncation against the time column.
4. **Data & formatting**:
   - Ensure the popover receives/exposes last output/activity timestamp (falling back to start time if no output yet) and completion timestamp from in-memory exec job state (zero file I/O per `ai-docs/manuals/performance.md`), using existing dashboard i18n relative time formatting.

## Constraints & Manuals
- Read `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-typescript.md` (if TS modules apply), `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing matching paths.
- NEVER run `go test` locally on Windows; run Go tests on `w5090` via `D:/sys_lock.sh remote w5090 run <who> <min> --sync '<worktree>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
- Do NOT add any `Co-Authored-By` trailer to commits.

## Verification
- Add/update Go and JS tests covering running last-output relative time + elapsed, completed relative time + exit code, and row-1/row-2 layout structure.
- Run affected Go tests on `w5090` and frontend build/tests if applicable.
- Commit cleanly on `impl/develop/bg-exec-popover-time` using `ws/git.commit`.
