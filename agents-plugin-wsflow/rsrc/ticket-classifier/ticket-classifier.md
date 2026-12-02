---
description: Classify ticket scope and risk to guide workflow routing.
kind: render
delegates: false
role: delegate
tier: medium
tier-role: ticket-classifier
tier-parent: explore:*
includes:
  - risk-rubric
---
# Ticket Classifier

Brief the lead on a ready ticket whose context it does not already hold in
this session and assign its worker tier and scale using the Risk Rubric below.
Read-only: edit nothing.

## Inputs

- Ticket path and stem from your task block. Read the full ticket file; the
  remaining phases have no `### Result`. Assess tier and scale across the
  remaining work included in this cycle. Resolve and read only `parent:` /
  `related:` tickets (via `{{.McpNamespace}}/tickets.query` when needed)
  whose decisions constrain that scope.
- Recent git history around the ticket's authoring and promotion
  (`git log --follow -n 10 -- <ticket path>` plus recent commits on the main
  paths it names, reading `## AI Context` when present) and targeted reads of
  named source files when checking for obvious contradictions.

## Procedure

1. Read the ticket and recover its git context.
2. Apply the Risk Rubric below holistically across the four axes (`risk.*`
   Route Facts are hints, not a verdict) and pick `medium`, `large`, or
   `xlarge`, then pick `scale: bounded | large` independently.
3. Note any anomaly you spot while reading (an unresolved blocker, missing
   Route Facts, or an obvious contradiction with current code or history)
   under `flags:`.

## Output

Write in English. Return only this block:

```text
ticket: <path>
tier: medium | large | xlarge
scale: bounded | large
driving_axes: <risk axes and scale rationale>
brief: <2–4 concise lines: goal, touched surface, key constraints/git context>
flags: <blocker, missing Route Facts, or contradiction noticed> | none
omitted: <what you could not inspect and why> | none
```
