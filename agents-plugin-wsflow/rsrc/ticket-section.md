## Ticket ({{.SkillNamespace}}:lead-ticket)

Lead drafts tickets and settles user decisions; `ticket-handler` runs `ready/` promotion, epic review, `ready/` revisions, and `populate-facts` grounding.

### Inputs

Read `{{.McpNamespace}}/convention.read(name: "ticket-conventions")` once/session. Load `tickets.template(type)` for new tickets; check **both `tickets.checklist` phases (`content` and `intent`)** against written text; read target plus constraining graph tickets.

### Write

- **Trace first:** check drafts against `## Decisions`, `## Constraints`, phases, verification, `## Prior Decisions`, and changed workflow rules. Fix contradictions and raise knock-ons together; keep triggers queued; reopen confirmed decisions instead of self-applying edits.
- **Confirmed decisions only:** persist only user-confirmed decisions, handler `auto_confirmed:` items, and low-risk decisions autonomously settled by the lead on an active rubber-stamp whiteboard topic (subject to its hard exclusions, audit-summary, and standing-quote rules). **Never put unconfirmed decisions into `## Decisions`, even as working state**; queue alternatives, scope, cleanup, and mechanisms first. Research `Proposals` and `Open Questions` are non-authoritative.
- Record `Rejected:` alternatives, constraints, manuals, verification, obsolete code to retire, and approved mockup links.
- Create via `tickets.create_empty`; move/close via `tickets.move`/`tickets.close` (use `git mv` only when those tools are unavailable or fail due to an environment error, never to bypass a review-gate or lease refusal). Never edit `.done/` or `.dropped/`. Frontmatter `title:` uses `workflow.lang` (else English); body/H1 English, ASCII stem.
- Keep epics board-level; draft children separately. `### Result` freezes plan text — append `#### Edition (<hash>) - <date>` for tweaks.

### Open Decision Queue

- Queue **every** unconfirmed ticket-changing item. Placement choices (stem, initial status, epic child vs. standalone, commit) are `announced` or `technical`, never `policy`; both require **explicit user acknowledgement before `## Decisions`** (even if skipped in chat)—except low-risk items the lead autonomously settles while the ticket's whiteboard topic has rubber-stamp active (excluding Ship Final Gate, destructive/irreversible actions, breaking compatibility boundaries, Approval Protocol boundaries, and other genuine risks; record the standing-quote assumed answer and concise audit summary on the topic). On unclear reach, state your reading and keep `[open]`.
- One explicit ack confirms presented `announced` and `technical` items (not unanswered `policy`); policy answers alone leave them `[open]`; new items need their own ack. Objections/undercutting answers reclassify an item as `policy` under its ID; hold open-policy consequences for next round.
- For non-research tickets, create the ticket first with `## Open Decision Queue`, `Last ID: (nn)` (minting new IDs above the highest across task, replies, and members), and `(nn) [open] [policy|technical|announced] <decision>` (`open`/`confirmed`/`rejected`/`deferred`); shared items keep one ID across tickets. Body: policy context/options/rec, announced citation, or technical `<X> over <Y> - <reason>`.
- Settle each item then remove it from the queue: `confirmed` → `## Decisions` (technical `<Y>` → `Rejected:`); meaningful rejections → `Rejected:` (else drop); `deferred` → `## Constraints` (out of scope). Corrections reopen and drop from `## Decisions`.
- Delete the **entire queue section** once no `[open]` items remain (both groups acknowledged and no policy item left), without re-showing confirmed items.
- Research tickets use `## Outcome Ledger`, never `## Open Decision Queue`. For research-derived children, only the Outcome Ledger is authoritative (`Verified Findings` = evidence, `Confirmed Decisions` = contract); if absent, ask to add one or settle via the derived child's queue (never on the research ticket).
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
- **`revise`:** worker's worktree, `impl` branch; launch `ticket-handler:<size>` with `<size>` = worker tier +1 (capped `xlarge`), `worktree: <path>`, the original worker tier input, and **`proposed_resolution:` verbatim** (the reviewer runs at that elevated selected `<size>`).
- Subagents lack tools/tier → render and run handler yourself, routing asks to user.
- Continue the **same handler** across rounds:
  - `decisions`: ask per ODQ rules; send per-ID digest (`confirmed`|`rejected`|`deferred`|`corrected`, which reopens) with reasons and ack.
  - `awaiting-confirmation` (conditional): handler auto-proceeds to move/commit when edits are strictly factual/mechanical or auto-confirmed, stamps are current, and overrides allow. When it stops (lead-settled `decisions`, substantive rework, `revise` drift beyond `proposed_resolution:`, or override disabling auto-confirm), **read tickets in full**, check intent, return corrections; **never edit tickets yourself** (stamp hashes body). Reply `confirm` if clean (no user round).
  - `done`: relay settlement, `auto_confirmed:`, `changes:`, `self_audit:` (when design skipped), `follow_ups:` (when any); `populate-facts` adds `edited:`, `corrections:`, `decision_gaps:`, `unverified:`, `prior_contradictions:`, `relations:`, `Evidence:`, `omitted:`. `revise` returns to `## Run`.
  - `blocked`: relay stems, blocker, and stop.

### Drop, close, stops, and output

- Drop via `{{.McpNamespace}}/tickets.close(stem, status: "dropped")` (ungated). Closing to `.done/` stays worker-owned unless requested, while plain folders, `review_phase` set to `off`, and deterministic pure-docs or non-code diffs auto-allow. Code-bearing `done` closes require an independent same-daemon `read-only` receipt in the clone-local project store, and a refused close must never be bypassed with raw `git mv`. After `tickets.close` (done or dropped), review any reverse-dependent notices it reports and relay the affected tickets. When `tickets.close` exposes `review_gate_override` (check `{{.McpNamespace}}/doc` if needed because older servers reject undeclared arguments), only a top-level lead may pass `review_gate_override: true` with a non-blank `reason` for rare exceptions such as a lead-approved `review-scope` `skip` on a code-bearing diff or a cross-machine review lacking a local receipt.
- Stop on unsettled queue items (except `auto_confirmed:` or low-risk items settled under an active rubber-stamp whiteboard topic), blocked handler, or unagreed persistence.
- Occupied `impl/*` root → `housekeeping` worktree (launch handler there); **`revise` writes on the worker's `impl` branch**.
- Commit lead writes via `{{.McpNamespace}}/git.commit` with `expected_branch`; handler commits its own edits.
- Next: after drafting an actionable ticket, propose `ready/` promotion as the recommended default through a policy ask (post a `wb:add` ask when using the whiteboard)—except on an active rubber-stamp whiteboard topic, where the lead may autonomously promote low-risk tickets to `ready/` (recording the concise audit summary on the topic) unless a hard exclusion or genuine risk requires user confirmation; park it in `todo/` only when the user explicitly opts for backlog. Epic children and confirmations also go to the user by ask (under the same low-risk rubber-stamp exception when active). Start Run for `ready/` tickets dispositioned to start now. Immediately after promoting to `ready/`, tell the user the ticket's execution disposition, exactly one of: start now; queued into a parallel batch (name it) or execution queue; held on a prerequisite or policy (name it); retained in backlog. Standalone Ticket runs end with one `Ticket: ai-docs/tickets/<status>/<stem>.md` line per written ticket, grouped last at the end.
