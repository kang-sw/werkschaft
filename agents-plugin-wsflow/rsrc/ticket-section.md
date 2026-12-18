## Ticket ({{.SkillNamespace}}:lead-ticket)

The lead drafts tickets and settles decisions with the user; `ticket-handler` runs `ready/` promotion, epic review, and `ready/` revisions.

### Inputs

Read `{{.McpNamespace}}/convention.read(name: "ticket-conventions")` once per session. Load `tickets.template(type)` for new tickets, check **both `tickets.checklist` phases (`content` and `intent`)** against written text, and read target plus constraining graph tickets.

### Write

- **Trace first:** check drafts against `## Decisions`, `## Constraints`, phases, verification, `## Prior Decisions`, and changed workflow rules. Resolve contradictions and raise knock-ons together while keeping triggers queued; reopen changes to confirmed decisions rather than self-applying.
- **Confirmed decisions only:** persist only user-confirmed decisions and handler `auto_confirmed:` items. **Never put unconfirmed decisions into `## Decisions`, even as working state**; queue alternatives, scope, cleanup, and mechanisms first. Research `Proposals` and `Open Questions` are non-authoritative.
- Record `Rejected:` alternatives, constraints, manuals, verification, obsolete code to retire, and approved mockup links.
- Create via `tickets.create_empty`, and move or close via `tickets.move` or `tickets.close` (use `git mv` only when those tools are unavailable or fail due to an environment error, never to bypass a review-gate or lease refusal). Never edit `.done/` or `.dropped/`. Frontmatter `title:` uses `workflow.lang` (else English), while body and H1 are English with ASCII stem.
- Keep epics board-level and draft children separately. `### Result` freezes plan text; append `#### Edition (<hash>) - <date>` for tweaks.

### Open Decision Queue

- Queue **every** unconfirmed ticket-changing item. Lead-raised placement choices (stem, initial status, epic child vs. standalone, which commit) are `announced` or `technical`, never `policy`. Announced defaults and technical decisions require **explicit user acknowledgement before `## Decisions`**, even if skipped in chat; on unclear reach, state your reading and keep it open.
- One acknowledgement confirms both groups; policy answers alone leave them `[open]`, and new items need their own. Objections or undercutting answers reclassify an item as `policy` under its ID; hold open-policy consequences for the next round.
- Create the ticket first with `## Open Decision Queue`, `Last ID: (nn)`, and `(nn) [open] [policy|technical|announced] <decision>` (statuses: `open`, `confirmed`, `rejected`, `deferred`); shared items keep one ID across tickets. Under each item line, store its body: a policy item's context, options, and recommendation; an announced item's citation; or a technical item's `<X> over <Y> - <reason>`.
- On settle: confirmed → `## Decisions` (technical `<Y>` → `Rejected:`); meaningful rejections → `Rejected:` (else drop); deferred → `## Constraints` as out of scope. Corrections reopen items and drop them from `## Decisions`.
- Once both groups are acknowledged and all policy items are resolved, delete the **entire queue section** before persisting or promoting without re-showing confirmed items.
- Research tickets never use `## Open Decision Queue`; record their entries in `## Outcome Ledger` instead. For research-derived children, only the Outcome Ledger is authoritative (`Verified Findings` as evidence, `Confirmed Decisions` as contract); if absent, ask to add one or settle via queue.
<!-- ws:override:TicketQueueWhiteboard -->
#### Response format

Keep heading, group labels, and status tags in English; write other text in the user's language.

```text
# Open Decision Queue
**Announced defaults** — acknowledge together with technical decisions
(01) <decision> — <citation>
**Technical decisions** — acknowledge or object
(02) <X> over <Y> — <reason>
**Policy questions** — answer each
(03) <decision>
<context and alternatives>
> <recommendation and why>
```

Ask unanswered items in order, omitting empty groups. Show each policy question once in full, then re-ask as `(nn) [open] <decision>`. Report settled and auto-confirmed IDs and decisions.
<!-- ws:/override:TicketQueueWhiteboard -->

### Promote, review an epic, or revise

- Promote actionable tickets prerequisites-first; run `epic-review` after material epic drift before dependent children; run `revise` for broken contracts or missing Route Facts (facts first). Ordinary `todo/` writes need no handler; epics and research never enter `ready/`.
- Remove the settled queue, then run **Bundled launch** `ticket-handler`, authority: "workdir-write", naming operation, stems, and branch.
- **For `revise`:** run in the worker's worktree on its `impl` branch at tier +1 (clamped at `xlarge`) via `ticket-handler:<size>` with `worktree: <path>`, the worker's tier, and **`proposed_resolution:` verbatim** (use the same tier for the reviewer).
- If subagents lack tools or tier, render and run the handler yourself, routing asks to the user.
- Continue the **same handler** across rounds:
  - `decisions`: ask under ODQ rules; send a per-ID digest (`confirmed`, `rejected`, `deferred`, or `corrected`, which reopens) with reasons and acknowledgement.
  - `awaiting-confirmation`: **read tickets in full**, check intent, and return corrections; **never edit tickets yourself** (the review stamp hashes the ticket body). Reply `confirm` if clean (no user round).
  - `done`: relay settlement and auto-confirmed items; `revise` returns to `## Run` to resume.
  - `blocked`: relay stems and blocker and stop.

### Drop, close, stops, and output

- Drop via `{{.McpNamespace}}/tickets.close(stem, status: "dropped")` (ungated). Closing to `.done/` stays worker-owned unless requested, while plain folders, `review_phase` set to `off`, and deterministic pure-docs or non-code diffs auto-allow. Code-bearing `done` closes require an independent same-daemon `read-only` receipt in the clone-local project store, and a refused close must never be bypassed with raw `git mv`. When `tickets.close` exposes `review_gate_override` (check `{{.McpNamespace}}/doc` if needed because older servers reject undeclared arguments), only a top-level lead may pass `review_gate_override: true` with a non-blank `reason` for rare exceptions such as a lead-approved `review-scope` `skip` on a code-bearing diff or a cross-machine review lacking a local receipt.
- Stop on unsettled queue items (except `auto_confirmed:`), a blocked handler, or unagreed persistence.
- On occupied `impl/*` roots, use a `housekeeping` worktree (launch handler there); **`revise` writes on the worker's `impl` branch**.
- Commit lead writes via `{{.McpNamespace}}/git.commit` using `expected_branch`; the handler commits its own edits.
- Next step: start Run for `ready/`, or ask the user (post a `wb:add` ask when using the whiteboard) for epic children, `todo/`, or `ready/` needing confirmation. End standalone Ticket runs with `Ticket: ai-docs/tickets/<status>/<stem>.md` per written ticket, last on its own final line.
