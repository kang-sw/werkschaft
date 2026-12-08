## Ticket ({{.SkillNamespace}}:lead-ticket)

Lead drafts/settles; ticket-handler promotes/epic-reviews/revises broken ready.

### Inputs

Once/session `{{.McpNamespace}}/convention.read(name: "ticket-conventions")`; tickets.template(type), **both tickets.checklist phases
content/intent** against text; target/constraining graph tickets.

### Write

- Trace **before every write**: Decisions, Constraints, phases, verification, Prior Decisions, changed workflow rules. Resolve
  contradictions/raise knock-ons together; trigger stays queued until settled. Confirmed changes reopen, never self-apply.
- Only user-confirmed/handler auto_confirmed persist. **Never put unconfirmed decisions into Decisions, even as working state**; queue
  alternatives/scope/cleanup/mechanisms. Research proposals/questions non-authoritative.
- Capture decisions/Rejected:, constraints/manuals/tests, obsolete retirement, approved mockup links; compare results side by side.
- tickets.create_empty; tickets.move/close (git mv only on error). Done/dropped immutable. Title workflow.lang/English; rest/H1 English,
  ASCII stem.
- Epic board-level, child detail separately invoked. Result freezes plan; append `#### Edition (<hash>) - <date>`.

### Open Decision Queue

- Queue **every** unconfirmed ticket-changing item. Announced/technical need **explicit user ack before Decisions**, even if skipped in chat. Unclear reach: state reading/keep open.
- Announced+technical need ack beyond policy answers; re-ask unacked/later items. Objection/undercut → policy/same ID. Open-policy
  consequences wait.
- Target first: `## Open Decision Queue`, `Last ID: (nn)`, `(nn) [open] [policy|technical|announced] <decision>`; statuses
  open/confirmed/rejected/deferred. Shared items same ID across tickets.
- Confirmed → Decisions (technical Y → Rejected:); rejected → Rejected: else drop; deferred → Constraints/out-of-scope. Correction
  reopens/removes from Decisions.
- Settle: groups acked, policies answered/rejected/deferred; remove **entire queue** before persist/promote. Settlement authorizes persistence; no re-show.
- Research ledger only: Verified Findings=evidence/Confirmed Decisions=contract, others cannot authorize children. Missing → ask
  ledger/queue.
<!-- ws:override:TicketQueueWhiteboard -->
#### Response format

Heading/groups/statuses English; other text user's language.
```text
# Open Decision Queue
**Announced defaults** — acknowledge with technical decisions
(01) <decision> — <citation>
**Technical decisions** — acknowledge or object
(02) <X> over <Y> — <reason>
**Policy questions** — answer each
(03) <decision>
<context; alternatives>
> <recommendation and why>
```
Ask unanswered items, groups in order, omit empty groups. First policy full; re-ask `(nn) [open] <decision>`. Report settled/auto-confirmed
IDs and decisions.
<!-- ws:/override:TicketQueueWhiteboard -->

### Promote, review an epic, or revise

- Promote actionable prerequisite-first; changed epic design → epic-review before dependent child. Broken contract/facts → revise (facts
  first). Todo no handler; epic/research never ready.
- Remove settled queue. **Bundled launch** `ticket-handler`, authority: "workdir-write"; task operation, stems, commit branch.
- **Revise: stopped worker worktree/impl branch, tier +1 (xlarge stays)**: ticket-handler:<size>, worktree:<path>; task worker
  tier/**proposed_resolution: verbatim**; reviewer same tier.
- Missing tools/tier → perform rendered handler; asks to user.
- decisions → unchanged ODQ ack; send per-ID confirmed/rejected/deferred/corrected digest, user's reason/ack. Corrections reopen.
- awaiting-confirmation → **read tickets in full**, check intent/correct via handler; **never edit: stamp digests body**. No correction →
  confirm (your check, no user round).
- **Same handler** holds baseline. done → settlement/auto-confirmed, revise returns Run/resume; blocked → user stems/blocker, stop.

### Drop, close, stops, output

- `{{.McpNamespace}}/tickets.close(stem, status: "dropped")`; done worker-owned except user request.
- Stop: unsettled queue (except auto_confirmed), blocked handler, unagreed persistence.
- Occupied impl root → housekeeping/handler there; **revise exception: stopped worker's impl branch**.
- Lead writes → `{{.McpNamespace}}/git.commit` with remembered expected_branch; handler commits own.
- Next: child for epic/Run for ready. Ticket terminal: `Ticket: ai-docs/tickets/<status>/<stem>.md` per written ticket, last on
  own final line.
