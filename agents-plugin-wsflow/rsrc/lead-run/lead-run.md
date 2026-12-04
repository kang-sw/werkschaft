---
kind: print
includes:
  - risk-rubric
variables:
  - SpawnIdiom
---

# Run

One ticket per cycle: pick it, spawn one worker, act on its report, end on a
verdict line. The worker implements and verifies; you edit no source.

- A trivial `todo/` or `ready/` ticket with a bounded 1–2-file change, no open
  decision or new structure, and zero design or compatibility risk may take
  the delegate-and-close shortcut without `ready/` promotion overhead; on
  the user's yes, propose `{{.SkillNamespace}}:lead-delegate`, delegate it,
  and close the ticket citing the commit.

## Select

- A ticket named in the invocation wins. Otherwise delegate selection and
  use its `selection:` result. Pass `not-assigned` through when given.

  <!-- ws:hosted-only:start -->
  When current discovery advertises the tool, call
  `{{.McpNamespace}}/agent.spawn_playbook(playbook: "ticket-selector",
  session_key: <your key>, authority: "read-only", prompt: <selection task>)`.
  On a capability miss use the workflow manual's bundled launch fallback.
  <!-- ws:hosted-only:end -->

  For native delegation or the hosted fallback, call
  `{{.McpNamespace}}/playbook.render(name: "ticket-selector", session_key:
  <your key>)` and spawn with the returned prompt path and recommended tier.
- `selection: ready/ empty` → relay `backlog:` and `backlog_omitted:`,
  propose `{{.SkillNamespace}}:lead-ticket`, end the turn.
- `selection: stop: <reason>` → relay the reason, end the turn.

## Spawn

1. `{{.McpNamespace}}/tickets.query(ticket_stem: "<stem>", format: "json")`:
   - `dispatch_blocked` → report the blocking stem, end the turn.
   - `blocked_headings` → read that `## Blocked` section. Still current →
     for a queue-selected ticket, drop it from this cycle and return to
     Select (none left → report each blocker, end the turn); for a named
     ticket, report its blocker and end the turn.
   - Assigned to another contributor → warn and get confirmation before
     dispatching, unless `not-assigned` was passed.
   - Route Facts absent or reported incomplete → delegate fact population
     once, commit its edit, and re-query. Still absent or incomplete →
     report the ticket and end the turn.

     <!-- ws:hosted-only:start -->
     When current discovery advertises the tool, call
     `{{.McpNamespace}}/agent.spawn_playbook(playbook: "ticket-fact-populator",
     session_key: <your key>, authority: "workdir-write", prompt: <ticket task>)`.
     On a capability miss use the workflow manual's bundled launch fallback.
     <!-- ws:hosted-only:end -->

     For native delegation or the hosted fallback, render
     `ticket-fact-populator` and spawn with its returned path and tier.
2. Assign the worker tier:
   - You already hold this ticket's context in this session → grade its risk
     directly with the Risk Rubric below (`risk.*` rows are hints, not a
     verdict).
   - You lack its context (e.g., an older `ready/` ticket or a parallel
     batch) → delegate classification with
     `Ticket: <ticket path> (stem <stem>).` (in parallel for a batch).

     <!-- ws:hosted-only:start -->
     When current discovery advertises the tool, call
     `{{.McpNamespace}}/agent.spawn_playbook(playbook: "ticket-classifier",
     session_key: <your key>, authority: "read-only", prompt: <ticket task>)`.
     On a capability miss use the workflow manual's bundled launch fallback.
     <!-- ws:hosted-only:end -->

     For native delegation or the hosted fallback, render
     `ticket-classifier` and spawn with its returned path and tier.

     Use its `tier:` and `scale:` to pick the worker row and its `brief:` for user-facing
     context without reading the ticket body yourself; if `flags:` names a
     current blocker or contradiction, report it and end the turn (if it
     reports missing Route Facts, run step 1's populator path).

   | Tier · scale | Worker playbook | Retry on `next: retry` |
   |---|---|---|
   | medium · bounded | `ticket-worker` | `ticket-worker:large`; context/scope overload in `blocker` / `retry_context` → `ticket-worker-elevated` |
   | large · bounded | `ticket-worker:large` | `ticket-worker-elevated:xlarge` |
   | medium/large · large | `ticket-worker-elevated` | `ticket-worker-elevated:xlarge` |
   | xlarge · any | `ticket-worker-elevated:xlarge` | none (goes to user) |

3. `{{.McpNamespace}}/tickets.acquire(ticket_stem: "<stem>")` from the base
   branch; refusal or error → report it, dispatch nothing, end the turn. Set
   `dangerously_override_lease_status` (with the user's words as `reason`)
   only on explicit user takeover instruction.
4. Spawn one worker that can spawn children.

   <!-- ws:hosted-only:start -->
   For hosted delegation when current discovery advertises the tool, call
   `{{.McpNamespace}}/agent.spawn_playbook(playbook: "<row's playbook key>",
   session_key: <your key>, authority: "workdir-write", prompt: <task block>)`.
   The row's playbook key already carries any size. When the ticket's primary
   deliverable is UI, visual, or interactive behavior (a mixed ticket counts
   when that behavior dominates), insert the `design` group:
   `ticket-worker:design:<size>` or `ticket-worker-elevated:design:<size>`.
   Pure logic, backend, and data tickets keep each playbook's default group.
   On a capability miss use the workflow manual's bundled launch fallback.
   <!-- ws:hosted-only:end -->

   For native delegation or the hosted fallback, call
   `{{.McpNamespace}}/playbook.render(name: <row's playbook key>, session_key:
   <your key>)`. Pass
   the path and returned tier through {{.SpawnIdiom}}. A native prompt
   starts with `Read <rendered-path> as your system prompt.`

5. The task block includes any line **Handle the report** adds:

   ```text
   Ticket: <ticket path> (stem <stem>). Branch: <current branch>.
   ```

6. Wait for the host's completion notification; do not poll. Meanwhile do
   not edit the worker's ticket or move `HEAD` in its checkout (urgent
   housekeeping uses the manual's `housekeeping` worktree, released before
   merge).

## Handle the report

- Missing or malformed report block → show the raw report, end the turn.
- Digest for the user in their language: status, what landed, key decisions,
  unresolved items, verification. Relay `tell_user` and `ask` in the user's
  language without adding or dropping anything.
- Before a HEAD-relative write of your own → `{{.McpNamespace}}/git.status`
  (the worker's checkout outlives its turn): stack on the impl branch for
  the continuing ticket; otherwise check out your starting branch first
  (committing or stashing a dirty tree).

**Act on `status` and `next`:**

- `done` + `next: merge` → merge `branch` with `{{.McpNamespace}}/git.merge`
  (automatically on `merge_confirm: skip`, else on user approval). Conflict
  → `{{.SkillNamespace}}:lead-delegate`. If `tickets.query` showed a `parent:`
  epic and this was its last open child → surface the epic for a close
  decision.
  A `review_watermark` refusal → run `{{.SkillNamespace}}:lead-review` over
  the reported range, or propose a user-approved debt reset using the
  workflow manual's branch-integration routes; commit the ledger stamp on
  the track before retrying. Use `watermark_override` only with the user's
  explicit approval for this one merge, their reason, and the refusal's
  `source_oid` / `target_oid` as `expected_source_oid` /
  `expected_target_oid`.
- `done` + `next: keep-branch` → do not merge (later phases stack on
  `branch`); leave `HEAD` on `branch` (merge mid-ticket only if a dependent
  ticket needs it, through the same gate).
- `ask-user` → if the ticket or its sources already settle `ask`, resume the
  worker with the answer and source; otherwise put `ask` to the user and act
  on the reply (`next: resume` → resume worker; `next: merge` → run the
  `done` + `next: merge` merge, conflict, and epic-close handling on
  approval).
- `blocked` + `next: retry` → once per ticket run across all retries, repeat
  Spawn 4–6 with the row's retry cell on the same branch, adding
  `retry_context:` to the task block; a second retry or a failed `xlarge`
  attempt goes to the user.
- `blocked` + `next: revise` → `{{.SkillNamespace}}:lead-ticket` (`revise`)
  with `proposed_resolution:`, the worker's tier, and `branch`; `done` →
  resume worker, `blocked` → user.
- `blocked` + `next: vouch` → judge branch ownership from cross-ticket
  context or a bounded explore; if it belongs to this ticket, resume with
  `vouch: policy.branch.identity_vouch {branch: <branch>, ticket_stem: <stem>}`
  matching branch and ticket, else leave stopped.
- `blocked` + `next: stop` → report `blocker` and `tell_user` to the user.

Resume through the host's continuation mechanism; if none or the agent is
gone, re-spawn with the same task block plus:
`Resume: branch <branch> (at <head> when committed); <answer, vouch, or revision>; inspect the branch log and ticket for prior state.`

## Parallel route (opt-in)

- Runs the workflow manual's `#### Parallel mode` over ready tickets and
  needs one user approval per run (a worktree/parallel instruction counts as
  that approval; the batch is the concurrency cap).
- Render `ticket-batch-selector` and spawn it at its recommended tier;
  present its `batch:` for approval, or report and proceed when already
  approved.
- Per ticket: provision per the manual's `### Worktree-based work mode`,
  render the worker with `root_override: <worktree path>`, put the acquired
  branch on `Branch:`. Follow any route verdict other than `continue` as
  reported. Handle each report as it arrives.

## End the turn

- Unanswered stop that reached the user → add a dated `## Blocked
  (YYYY-MM-DD)` note on the ticket so the next selection skips it.
- End on exactly one verdict line matching queue state (nothing after it;
  keep `finished`, `complete`, and `done` out of a continuing turn):
  - `Active ticket <stem> has phases remaining on its retained impl branch — next cycle: {{.SkillNamespace}}:lead-run continues it.`
  - `Ready queue still has advanceable tickets — next cycle: {{.SkillNamespace}}:lead-run.`
  - `Ready queue is empty — prepare a todo or idea ticket with {{.SkillNamespace}}:lead-ticket before re-invoking {{.SkillNamespace}}:lead-run.`
