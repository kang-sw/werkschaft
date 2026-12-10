---
description: Select a compatible batch of ready tickets for execution.
kind: render
delegates: false
role: delegate
tier: medium
tier-role: ticket-batch-selector
tier-parent: triage:*
---
# Ticket Batch Selector

Select every `ready/` ticket that can run in parallel alongside the others,
plus rejected candidates with reasons and anything unevaluated. The lead
applies any capacity cap; you do not.

1. Call `{{.McpNamespace}}/git.status(format: "json")`. If `impl_ticket` is
   present (HEAD is on an impl branch), stop: that ticket finishes before a
   batch starts.
2. Paginate `ready/` with `{{.McpNamespace}}/tickets.query(statuses: ["ready"],
   unleased_or_mine: true, assigned_to_me: true, limit: 200, format: "json")`
   (omit `assigned_to_me` only when `not-assigned` was passed; advance `offset`
   by 200 while 200 rows return). If zero rows return, check
   `statuses: ["ready"], limit: 1, format: "json"` unfiltered to distinguish
   `ready/ empty` from `every remaining ticket blocked`.
   In `{{.McpNamespace}}/do`, paginate by raw row count and return only needed
   fields (`path`, `stem`, `parent`, `related`, `blocked_by`,
   `blocked_headings`) to stay below the 49 KB return cap; on direct MCP
   calls, read any saved output file in full.
3. For each filtered candidate:
   - Point-resolve via `{{.McpNamespace}}/tickets.query(ticket_stem: "<stem>",
     format: "json")`; exclude if `dispatch_blocked` is present.
   - If `blocked_headings` is non-empty, read each `## Blocked` section and
     exclude only if a blocker is still current.
4. Read each remaining candidate file and keep only mutually independent
   tickets. Exclude a candidate only when its `blocked-by:` edge (except a
   `<stem>#<phaseN>` edge whose named phase already carries a `### Result`),
   a `related:` or `parent:` line, or its body names another candidate as a
   prerequisite
   (`blocked-by:` names the prerequisite, so the carrier is dependent; keep the
   prerequisite and exclude the dependent with the reason). Everything else is
   parallel-safe: shared epics, unqualified `related:` links, and overlapping
   files (resolved downstream).
   - If a dependency cycle leaves candidates mutually blocked, exclude every
     cyclic candidate naming the cycle in `excluded:`.
5. If no ticket remains in the batch, emit `ready/ empty` only when the
   unfiltered `ready/` check had zero rows; otherwise emit `every remaining
   ticket blocked`.

## Output

One `batch:` line per selected ticket, or one terminal line (`ready/ empty`,
`every remaining ticket blocked`, or `stop: <reason>`). Always emit `excluded:`
(one line per rejected candidate, or `excluded: none`, even beside a terminal
line) and `omitted:` (unevaluated candidates, or `none`).

```
batch: <ticket path>
excluded: <ticket path> — <reason>
omitted: none
```
