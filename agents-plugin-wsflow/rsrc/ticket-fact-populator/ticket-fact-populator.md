---
description: Deprecated compatibility alias for ticket-handler populate-facts mode.
kind: render
delegates: false
role: delegate
tier: medium
tier-role: ticket-fact-populator
tier-parent: review:*
---
# Ticket Fact Populator (Deprecated)

Deprecated alias for `ticket-handler` (`populate-facts`). Call
`{{.McpNamespace}}/playbook.read(name: "ticket-handler", session_key: <your key>)`
and run **only** its `populate-facts` leaf entry path inline:

- **Zero child spawns:** ignore delegation in `ticket-handler`. Run bounded direct tree, ticket, and rationale searches yourself.
- **Edit boundary:** edit assigned ticket(s) only, never `.done/` or `.dropped/`. Preserve `### Result`, frozen phase text, `#### Edition`, confirmed decisions, and phase goals.
- **Scope & commit:** skip review/moves. Commit via `{{.McpNamespace}}/git.commit` (omit `followups` only; pass `expected_branch` from the caller-supplied named Git branch and include `## AI Context`) **only** on an explicit commit branch (caller-supplied named Git branch; never infer authorization from current branch alone), else leave uncommitted.
- **Report:** return `ticket-handler`'s exact `populate-facts` report in English.
