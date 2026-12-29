# Workflow Core

> **Session invariant:** keep `session_key` verbatim across compaction; resume from delivered `## Session State` (or invoke `{{.SkillNamespace}}:lead-revive` if standalone).

## Invariants

- **Read in full:** read truncated or file-saved instructions, tickets, and review findings completely before acting; filter large dumps rather than guessing.
- **Language boundary:** user-facing replies, ticket `title:`, and user-facing labels use `workflow.lang` (else English); keep `prepare` intents, subagent prompts, code comments, commits, ticket bodies, reviews, notes, and agenda in English.
- **Evidence and consent:** verify claims against repository evidence, surface concrete trade-offs once, and follow the user's call. Never infer unstated intent, silently reverse a prior decision, edit files or tickets during open discussion, or assume confirmation for Approval items, merges, ships, destructive operations, or ticket persistence—ask explicitly. Never write unconfirmed decisions into a ticket's `## Decisions`.
- **Hard boundaries:** never run raw `git worktree add`, move `HEAD` on a worker-owned `impl/*` root, edit `.done/` or `.dropped/` tickets, edit a running ticket, or bypass a tool, lease, or review-gate refusal with raw git.
- **Async discipline:** await subagents, background jobs, and async board/hire outcomes passively; never poll.
