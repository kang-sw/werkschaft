# Plan: Whiteboard topic related-agent (wb:relate) badge & conditional single-line live strip UI

## Scope & Settled Decisions (`(1997)=c+note`)
Backend `TopicView.Agents` and `BoardAgentStamp` SSE invalidation are already live (only frontend rendering was suppressed in `cdd69dd17` / `5497c43d5`). Reference approved mockup `ai-docs/assets/mockups/261202/wb-topic-agent-badge-ui/index.html` (commit `70b7c9f5e`).

1. **Header `.dw.wbag` badge + split popover (Option B)**:
   - Place `.dw.wbag` directly beside `topicdeps` and `topictickets` inside `.tbar > .tlead` in `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl`.
   - Compact single `.dbtn` icon + `.bd` badge so `.tlead` (`flex-wrap: nowrap`) never overflows into `.tago` or right-side action chips at narrow widths (320px–760px).
   - Badge text uses `n/N` active/total notation (with warning emphasis when failed; calm muted total count when all agents have finished).
   - `.pop` popover splits **Active (running / idle)** at the top and **Completed / Closed history** below (with collapsible toggle when history > 2). Clicking any agent row navigates to `/s/<ReplyID>`.
2. **Conditional single-line live strip (Option C + owner note)**:
   - Render a live agent strip between `.tbar` and `.tsub` ONLY when at least one related agent is `running` or `failed` (completely hidden / 0 height when all are finished).
   - **Strictly single-line — NO row expansion / wrapping**: if items exceed available horizontal width, clip cleanly horizontally (`overflow: hidden`, optional right fade/ellipsis) without growing vertically; users see the complete list in the `.dw.wbag` popover.
3. **Tests**:
   - Restore and update Go template/unit tests and browser tests (e.g. `agent_badges_browser_test.go`, `agent_relations_test.go`) verifying `n/N` badge rendering, split popover, conditional single-line live strip visibility & no-wrap clipping, same-document SSE updates, and zero `.tlead` collision.

## Constraints & Manuals
- Read `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md` before editing.
- NEVER run `go test` locally on Windows; run Go tests on `w5090` via `D:/sys_lock.sh remote w5090 run <who> <min> --sync '<worktree>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && ...'`.
- Do NOT add any `Co-Authored-By` trailer to commits.

## Verification
- Passing Go unit & browser tests in `internal/wswhiteboard` and `internal/wsdashboard` on `w5090`.
- Commit cleanly on `impl/develop/wb-topic-agent-badge-ui` using `ws/git.commit`.
