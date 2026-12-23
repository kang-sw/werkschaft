## Ticket ({{.SkillNamespace}}:lead-ticket)

Lead drafts tickets and settles user decisions; `ticket-handler` runs `ready/` promotion, epic review, `ready/` revisions, and `populate-facts` grounding.

### Inputs

Read `{{.McpNamespace}}/convention.read(name: "ticket-conventions")` once/session. Load `tickets.template(type)` for new tickets; check **both `tickets.checklist` phases (`content` and `intent`)** against written text; read target plus constraining graph tickets.

### Write

- **Trace first:** check drafts against `## Decisions`, `## Constraints`, phases, verification, `## Prior Decisions`, and changed workflow rules. Fix contradictions and raise knock-ons together; keep triggers queued; reopen confirmed decisions instead of self-applying edits.
- **Confirmed decisions only:** persist only user-confirmed decisions and handler `auto_confirmed:` items. **Never put unconfirmed decisions into `## Decisions`, even as working state**; queue alternatives, scope, cleanup, and mechanisms first. Research `Proposals` and `Open Questions` are non-authoritative.
- Record `Rejected:` alternatives, constraints, manuals, verification, obsolete code to retire, and approved mockup links.
- Create via `tickets.create_empty`; move/close via `tickets.move`/`tickets.close` (`git mv` only on tool absence or environment error, never to bypass review-gate or lease refusals). Never edit `.done/` or `.dropped/`. Frontmatter `title:` uses `workflow.lang` (else English); body/H1 English, ASCII stem.
- Keep epics board-level; draft children separately. `### Result` freezes plan text — append `#### Edition (<hash>) - <date>` for tweaks.

### Open Decision Queue

- Queue **every** unconfirmed ticket-changing item. Placement choices (stem, initial status, epic child vs. standalone, commit) are `announced` or `technical`, never `policy`; both require **explicit user acknowledgement before `## Decisions`** (even if skipped in chat). On unclear reach, state your reading and keep `[open]`.
- One ack confirms both groups; policy answers alone leave them `[open]`; new items need their own ack. Objections/undercutting answers reclassify an item as `policy` under its ID; hold open-policy consequences for next round.
- Create the ticket first with `## Open Decision Queue`, `Last ID: (nn)`, and `(nn) [open] [policy|technical|announced] <decision>` (`open`/`confirmed`/`rejected`/`deferred`); shared items keep one ID across tickets. Body: policy context/options/rec, announced citation, or technical `<X> over <Y> - <reason>`.
- Settle: `confirmed` → `## Decisions` (technical `<Y>` → `Rejected:`); meaningful rejections → `Rejected:` (else drop); `deferred` → `## Constraints` (out of scope). Corrections reopen and drop from `## Decisions`.
- Delete the **entire queue section** once both groups are acknowledged and no policy item remains, without re-showing confirmed items.
- Research tickets use `## Outcome Ledger`, never `## Open Decision Queue`. For research-derived children, only the Outcome Ledger is authoritative (`Verified Findings` = evidence, `Confirmed Decisions` = contract); if absent, ask to add one or settle via queue.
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

### Promote, review an epic, revise, or populate facts

- Promote actionable tickets prerequisites-first; run `epic-review` after material epic drift before dependent children; run `revise` for broken contracts (facts first if Route Facts are missing); run `populate-facts` to ground facts, `## Prior Decisions`, `## Route Facts`, and `- Convention:` sync without Sage review or moves (commits only with a commit branch). Ordinary `todo/` writes need no handler; epics and research never enter `ready/`.
- Delete settled queues, then run **Bundled launch** `ticket-handler`, authority: "workdir-write", naming operation, stems/paths, and branch (optional commit branch for `populate-facts`).
- **`revise`:** worker's worktree, `impl` branch, tier +1 (clamped `xlarge`) via `ticket-handler:<size>` with `worktree: <path>`, worker's tier, **`proposed_resolution:` verbatim** (same tier for reviewer).
- Subagents lack tools/tier → render and run handler yourself, routing asks to user.
- Continue the **same handler** across rounds:
  - `decisions`: ask per ODQ rules; send per-ID digest (`confirmed`|`rejected`|`deferred`|`corrected`, which reopens) with reasons and ack.
  - `awaiting-confirmation` (conditional): handler auto-proceeds to move/commit when edits are strictly factual/mechanical or auto-confirmed, stamps are current, and overrides allow. When it stops (lead-settled `decisions`, substantive rework, `revise` drift beyond `proposed_resolution:`, or override disabling auto-confirm), **read tickets in full**, check intent, return corrections; **never edit tickets yourself** (stamp hashes body). Reply `confirm` if clean (no user round).
  - `done`: relay settlement, `auto_confirmed:`, `changes:`, `self_audit:` (when design skipped), `follow_ups:` (when any); `populate-facts` adds `edited:`, `corrections:`, `decision_gaps:`, `unverified:`, `prior_contradictions:`, `relations:`, `Evidence:`, `omitted:`. `revise` returns to `## Run`.
  - `blocked`: relay stems, blocker, and stop.

### Drop, close, stops, and output

- Drop via `{{.McpNamespace}}/tickets.close(stem, status: "dropped")` (ungated). `.done/` closes stay worker-owned unless requested; plain folders, `review_phase: off`, and deterministic pure-docs/non-code diffs auto-allow. Code-bearing `done` closes need an independent same-daemon `read-only` receipt in the clone-local store; never bypass refusals with raw `git mv`. Where `tickets.close` exposes `review_gate_override` (check `{{.McpNamespace}}/doc` — older servers reject undeclared args), only top-level leads may pass `review_gate_override: true` + non-blank `reason` for rare exceptions (e.g., lead-approved `review-scope` `skip` on code or cross-machine review lacking a local receipt).
- Stop on unsettled queue items (except `auto_confirmed:`), blocked handler, or unagreed persistence.
- Occupied `impl/*` root → `housekeeping` worktree (launch handler there); **`revise` writes on the worker's `impl` branch**.
- Commit lead writes via `{{.McpNamespace}}/git.commit` with `expected_branch`; handler commits its own edits.
- Next: start Run for `ready/`, or ask user (`wb:add` ask on whiteboard) for epic children, `todo/`, or `ready/` needing confirmation. Standalone Ticket runs end with `Ticket: ai-docs/tickets/<status>/<stem>.md` per written ticket, last on its own final line.
