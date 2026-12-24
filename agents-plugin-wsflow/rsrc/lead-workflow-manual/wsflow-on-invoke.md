## On: invoke

<!-- ws:delegation=on -->
Continue the invoking flow without acknowledgement. Core flows (`{{.SkillNamespace}}:lead-ticket`, `{{.SkillNamespace}}:lead-delegate`, `{{.SkillNamespace}}:lead-run`, `{{.SkillNamespace}}:lead-review`) live in the sections below; delegation posture is governed only by `workflow.prefer_subagent` (generic `### User preferences` entries never override it) and routes through those flows and their handlers or workers, never around them. Section stops and outputs are local; chained flows (e.g. Run → Ticket `revise` → Run) end by the outermost caller's rule.
<!-- /ws:delegation -->
<!-- ws:delegation=off -->
Continue the invoking flow without acknowledgement. Core flows (`{{.SkillNamespace}}:lead-ticket`, `{{.SkillNamespace}}:lead-delegate`, `{{.SkillNamespace}}:lead-run`, `{{.SkillNamespace}}:lead-review`) live in the sections below; `workflow.prefer_subagent` is `off` (the sole delegation knob; generic `### User preferences` entries never override it), so direct lead work is permitted alongside optional delegation while ticket, review, authority, and merge gates stay in force. Section stops and outputs are local; chained flows (e.g. Run → Ticket `revise` → Run) end by the outermost caller's rule.
<!-- /ws:delegation -->

MCP schemas govern parameters. **Read truncated or file-saved instructions, tickets, and review findings in full before acting**; for large data or `{{.McpNamespace}}/do` scratch spills, filter in JS or delegate the path instead of reading raw dumps in full. One key tracks one workflow in one worktree or plain folder; reuse it across calls and compaction.

**Language boundary.**
- User-facing text uses `workflow.lang` when set, else English: user replies (chat and whiteboard), ticket frontmatter `title:`, and user-facing agent labels.
- Everything else stays English regardless of the conversation's language: compaction summaries (`{{.McpNamespace}}/compact`), agenda and note entries, agent/peer mail (`{{.McpNamespace}}/mailbox.send`), subagent prompts, `toolSummary` values, code comments, commits, ticket bodies and H1, and review artifacts.
