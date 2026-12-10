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
   - `missing` or `ambiguous`: call `{{.McpNamespace}}/git.status(format: "text")` and stop
     with its nudge line verbatim.
3. Without `impl_ticket`, list `ready/` via
   `{{.McpNamespace}}/tickets.query(statuses: ["ready"], unleased_or_mine: true,
   assigned_to_me: true, limit: 200, format: "json")` — omit `assigned_to_me`
   only when the run passed `not-assigned` (`assigned_to_me` is a safe no-op
   when assignee-awareness is off). If 200 rows return, paginate with `offset`
   increments of 200 until fewer than 200 return.
   In `{{.McpNamespace}}/do`, paginate by raw row count and return only needed
   fields (`path`, `stem`, `status`, `title`, `parent`, `related`,
   `blocked_by`, `blocked_headings`, `result_present`, `unresolved_phases`)
   to stay below the 49 KB return cap; on direct MCP calls, read any saved
   output file in full. Apply this to the backlog listing in step 4 too.
   - For any candidate with non-empty `blocked_headings`, read each `## Blocked`
     section and skip the ticket only if a blocker is still current.
   - Prefer remaining candidates in order: in-progress (`result_present` is
     true and `unresolved_phases` is non-empty); named as prerequisite by
     another ready ticket's `blocked_by` edge (falling back to `related`/
     `parent` prose when none); then oldest. Both `result_present` and
     `unresolved_phases` reflect only the ticket file in the local board
     checkout; they do not inspect `### Result` entries that exist only on an
     unmerged `impl/*` branch, so an in-progress ticket whose latest phase
     result is still unmerged reads as not yet started there.
   - Before returning the top-ranked candidate, point-resolve via
     `{{.McpNamespace}}/tickets.query(ticket_stem: "<stem>", format: "json")`.
     Skip it if `dispatch_blocked` is present and try the next ranked
     candidate; if none is runnable, use the unfiltered check below.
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
