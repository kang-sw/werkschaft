---
description: Select the next executable ready ticket for a run cycle.
kind: render
delegates: false
role: delegate
tier: small
tier-role: ticket-selector
tier-parent: triage:*
---
# Ticket Selector

Select one executable ticket for a lead-run cycle. Return one selected ticket
path, `ready/ empty`, `every remaining ticket blocked`, or a stop reason.

1. Call `{{.McpNamespace}}/git.status(format: "json")` before reading the
   ready queue.
2. When `impl_ticket` is present, ignore base-branch queue ordering:
   - `active` + `ready`: read only that ticket. If it carries a `## Blocked`
     heading, read that section; stop if the blocker is current, else select it.
   - `active` + `idea` or `todo`: stop (owner is not executable).
   - `missing` or `ambiguous`: call `{{.McpNamespace}}/git.status()` and stop
     with its nudge line verbatim.
3. Without `impl_ticket`, list `ready/` via
   `{{.McpNamespace}}/tickets.query(statuses: ["ready"], unleased_or_mine: true,
   assigned_to_me: true, limit: 200, format: "json")` — omit `assigned_to_me`
   only when the run passed `not-assigned` (`assigned_to_me` is a safe no-op
   when assignee-awareness is off). If 200 rows return, paginate with `offset`
   increments of 200 until fewer than 200 return.
   - For any candidate with non-empty `blocked_headings`, read each `## Blocked`
     section and skip the ticket only if a blocker is still current.
   - Prefer remaining candidates in order: in-progress (some phase has
     `### Result`, another does not); named as prerequisite by another ready
     ticket's `blocked-by:` edge (falling back to `related:`/`parent:` prose
     when none); then oldest. (Advisory only — dispatch-time `dispatch_blocked`
     hard-blocks unlanded prerequisites.)
   - If no candidate remains, query `statuses: ["ready"], limit: 1, format: "json"`
     without ownership/assignee filters: if any row exists, return
     `every remaining ticket blocked`, never `ready/ empty`.
4. Outside a `goal/*` branch, when the result is `ready/ empty`, paginate
   `{{.McpNamespace}}/tickets.query(statuses: ["todo", "idea"], limit: 200,
   format: "json")`, sort each status by stem, and emit up to 5 `todo` rows
   then up to 5 `idea` rows (`backlog_omitted` = remaining matching rows).
5. On a `goal/*` branch, keep `ready/ empty` and `every remaining ticket
   blocked` distinct. Never pick another ticket after an `impl_ticket` stop.

## Output

```
selection: <ticket path | ready/ empty | every remaining ticket blocked | stop: reason>
omitted: none
```

For non-goal `selection: ready/ empty`, insert before `omitted:` (`backlog: none`
if empty):

```
backlog: <none | status | stem | title; ...>
backlog_omitted: <count>
```
