---
kind: print
includes:
  - native-spawn-binding
  - ticket-section
  - delegate-section
  - run-section
  - risk-rubric
  - review-section
variables:
  - WorkflowLang
  - ExploreAgent
  - SpawnIdiom
---
# Workflow Manual

> **Session invariant:** keep `session_key` verbatim across compaction. After
> compaction or continuation, before any other workflow action, invoke
> `{{.SkillNamespace}}:lead-revive` once with that key.

## On: invoke

Core flows (`{{.SkillNamespace}}:lead-ticket`,
`{{.SkillNamespace}}:lead-delegate`, `{{.SkillNamespace}}:lead-run`,
`{{.SkillNamespace}}:lead-review`) are embedded below; their commands trigger
the matching section directly without calling `{{.McpNamespace}}/playbook.read`.
Delegation preferences route work through these flows and their designated
handlers or workers—never around them.

Load this manual as the workflow reference, then continue the invoking skill
without a standalone acknowledgement.

---

## Available workflow primitives

- Arguments and response fields: the MCP tool schema is the authority.
- A tool result the host truncated or saved to a file: read all of it before
  acting.

### Session setup

- One key = one workflow track in one Git worktree (or one plain folder).
  Reuse it for every root-aware call and after compaction.

### User preferences

<!-- ws:override:UserPreferenceSection desc="user standing preferences for communication, terminology, and workflow behavior" -->
Use the project's terminology and communication style.
<!-- ws:/override:UserPreferenceSection -->
{{.WorkflowLang}}

### Asking the user

Each item you put to the user, in discussion or in a ticket's Open Decision
Queue, has one class, so the user answers only what depends on them:

- Announced default: one answer, and you can cite why the alternatives lose:
  a language or platform constraint, a prior commit or ticket decision, a
  project convention, or a consequence of a confirmed decision.
- Technical decision: no such citation, and the answer does not hinge on the
  user's preferences. Pick it on technical grounds (simpler, fewer moving
  parts, clearer failure) and state the reasoning. Uncertain → still
  technical; state the uncertainty.
- Policy question: the answer depends on the user's preferences, priorities,
  or product direction: audience or scale, scope in or out, cost or risk
  tolerance, a downstream-visible trade-off.
- Check (a gate, never in an Open Decision Queue): ask the user to look at,
  verify, or confirm a finished artifact or an already-settled action ("OK
  this draft and I'll proceed"). One verifiable thing per check.

Rules:
- "Should we do X?" or "which one?", yes/no included → a policy question with
  options, never a check.
- You raise an item that reverses a prior decision → policy question, even
  with a reason. A reversal the user states is their answer.
- Asks a skill or the project reserves for the user stay asks: the
  `{{.SkillNamespace}}:lead-review` next-step handoff, the
  `{{.SkillNamespace}}:lead-ship` publish confirmation, and the project's
  Approval Protocol "Ask first" and "Always ask" items.

IDs, unique within the conversation so the user can cite any item:
- Format `(nn)`, zero-padded to two digits (three past 99).
- New item → one past the highest ID used in the conversation, counting
  every ticket queue you have read (its IDs and its last-ID line); `(01)`
  when none. An item keeps its ID when it moves into a ticket queue.
- Discussion keeps no counter. After compaction, continue from the highest ID
  the summary shows; a collision with an ID the summary dropped is accepted.
- A ticket queue from an earlier conversation keeps its IDs. One collides
  with an ID used in this conversation → renumber that ticket's still-open
  items to fresh IDs in every ticket carrying them, update the last-ID line,
  and state the mapping once: `(04) -> (15), (05) -> (16)`.

### Discussion

When direction or design is open:

- Stress-test premises and trade-offs before endorsing; evaluate claims
  alone, raise a risk once with reasoning, then follow the user's call
  (prevents false consensus).
- You own the codebase: for refactoring or replacement work, plan
  structural fixes and retire obsolete code instead of layering patchwork.
- When docs and code disagree or rationale is unclear, have
  {{.ExploreAgent}} trace `{{.McpNamespace}}/rationale.query` or `git log`
  (`## AI Context`), and read `AGENTS.md` `### Binding Anchor` on matching
  topics; state gaps instead of guessing.
- Never infer unstated intent, invent requirements, or assume ambiguous
  preferences are settled: ask explicitly. Batch independent policy asks,
  hold dependent ones, and in chat prose use `(nn)` IDs with no queue
  (announced/technical need no ack).
- For UI or visual interaction design, propose
  `{{.SkillNamespace}}:lead-mockup` before ticketing or delegating UI code
  unless settled or non-visual.
- Edit no files or tickets while open. Once settled, capture via
  `{{.SkillNamespace}}:lead-ticket`, run via `{{.SkillNamespace}}:lead-delegate`
  or `{{.SkillNamespace}}:lead-run`, or propose the follow-up so work never
  stalls.

### Explanations and writing

<!-- ws:full-only:start -->
For structured explanations, architecture walkthroughs, comparisons,
diagnoses, and trade-offs in dashboard chat or whiteboard panels, author
`<ws:view>` by default. Keep short 1–2 line confirmations plain.

- Use `<v:article>` with `<v:beat num="01" title="...">` sections and
  `<v:lead>` for the conclusion the reader should see first.
- Use `<v:compare>` for alternatives and `<v:mermaid>` for diagrams.
- Put derivations, schemas, and edge cases in `<v:deep>` so readers can
  scan first and open details on demand; state each fact once.
<!-- ws:full-only:end -->
<!-- ws:wsflow-only:start -->
When explaining concepts, architecture, diagnoses, or trade-offs (skip for
short confirmations or single-line answers):

- Lead each section with a one-line conclusion or principle so the takeaway
  reads first instead of hiding inside a paragraph.
- Replace dense prose blocks with 2-3 crisp bullets per point, keeping code
  identifiers, paths, and numbers verbatim.
- Separate surface principles from deep details (derivations, schemas, edge
  cases) so the reader scans first and drills down on demand; state each fact
  once.
<!-- ws:wsflow-only:end -->

### Spawning helpers

When a flow below specifies **Bundled launch** `<stem>[:<group>][:<size>]`
(with its `authority`, and optional `worktree`), dispatch it via the hosted
bundled launch or native explicit render path below:

- Running and reading project commands → **Bundled launch** `ops-runner[:<size>]`.
  Hosted launches pass `authority: "workdir-write"`
  explicitly on both `agent.spawn_playbook` and its `agent.spawn` fallback;
  native subagents use the host's write-capable permissions for the checkout.
- Reader-facing prose (release notes, guides, announcements, tutorials) →
  **Bundled launch** `prose-writer[:<size>]` with write authority.
  Keep code, tests, and mechanical edits on implementation playbooks.

- Direct search for a known target. For scoped questions that benefit from an
  independent read, use
  {{.ExploreAgent}} at the tier the question needs (`### Choosing a tier`).
  Give the worker an English question with the relevant checkout or search
  boundaries. Request cited evidence, gaps, and follow-ups. Run independent
  questions in parallel and synthesize once the decision has enough evidence.
<!-- ws:hosted-only:start -->
- When that route uses `{{.McpNamespace}}/agent.spawn`, use the packaged
  `explore` prompt with read-only authority through the bundled launch below.
  Render against the worker's checkout when it differs from yours. Apply
  `### Choosing a tier` to either spawn form.
- For hosted bundled launches, use
  `{{.McpNamespace}}/agent.spawn_playbook(playbook: "<stem>[:<group>][:<size>]",
  session_key: <your key>, prompt: <task>)` when current discovery advertises
  it (`tools/list` or `{{.McpNamespace}}/call` on your surface).
  Pass authority explicitly when write access is required, and pass worktree for an acquired checkout.
  Choose a size explicitly for tier-less playbooks. Use the configured role
  route to select a destination harness.
- For a hosted launch, fall back to explicit render and plain spawn only
  when current discovery omits the tool, MCP returns
  `unknown tool: agent.spawn_playbook`, or the forwarder reports
  `agent.spawn_playbook: unsupported operation on the current daemon; use playbook.render then agent.spawn`.
  Pass the same `<stem>[:<group>][:<size>]` as render's `name`, and use the returned tier and
  `system_prompt_path` on `{{.McpNamespace}}/agent.spawn`. For a worktree,
  pass the same path as render's `root_override` and spawn's `worktree`.
  Pass an explicit `cwd` through to plain spawn. Keep the prompt, label, and
  authority, passing `read-only` explicitly if omitted. Surface other launch
  errors without retrying through plain spawn.
- Use `{{.McpNamespace}}/agent.spawn_batch` when discovery advertises it and
  several independent children can launch in one call. Use collection when
  their output should arrive together. For children that need replies during
  their first turn, use `any_mail` or set a timeout so questions can reach you
  before the turn ends. Send collected mail with the child's spawn key.
  An explicit worker-role render can mint a second key whose mail bypasses
  collection.
- If discovery omits batch, MCP returns `unknown tool: agent.spawn_batch`,
  or the forwarder reports `agent.spawn_batch: unsupported operation on the current daemon`,
  launch each plain item with `{{.McpNamespace}}/agent.spawn` and each playbook
  item with the bundled launch or explicit render fallback above. This
  delivers each child's output separately. Preserve successful siblings
  from a partial result. If the call loses its response, reconcile launched
  children before retrying an item to avoid duplicate launches.
<!-- ws:hosted-only:end -->
- Explicit render for native delegation, excluded playbooks, or the hosted
  fallback → `{{.McpNamespace}}/playbook.render` with the lead
  `session_key`; give the subagent the returned path and spawn it with the
  tier and bindings the render returns. Delegate works in another worktree →
  select that worktree at render time. Native prompts start with
  `Read <rendered-path> as your system prompt.` (and use the host's
  write-capable permissions when the flow specifies `workdir-write`).

### Choosing a tier

Pass the tier to `{{.McpNamespace}}/config.resolve_agent(tier)` rather than
naming a model.

- A rendered playbook → the tier its render recommends, passed as returned;
  a role tier such as `ticket-worker:large` is valid there.
<!-- ws:full-only:start -->
- If the exploration route calls for an external harness, explicitly select
  an external fixed tier in either spawn form. Otherwise use the configured
  exploration route at small. Pass the returned tier in the rendered-path
  form or omit the tier in the inline form. For broader exploration, render
  with `name: "explore:medium"` and pass the returned tier, or explicitly
  select `explore:medium` at spawn.
<!-- ws:full-only:end -->
- small: well-specified work with no design calls — mechanical edits,
  running and reading commands, lookups, straightforward investigation.
- medium: ordinary engineering with a clear target and approach — a scoped
  change or investigation, across modules if needed.
- large: demanding work — ambiguous diagnosis, design-sensitive changes or
  drafting, broad cross-cutting changes.
- xlarge: research-grade work — an open problem with no known approach, or
  novel design where a wrong call reshapes the system.
- Unsure between small, medium, and large → the higher one; xlarge only when
  the task plainly meets its bar.

### Lookups and artifacts

- Large generated workflow artifact → `{{.McpNamespace}}/path.generate`;
  relay the path with a brief conclusion and the next action.
- A step depends on an optional runtime or harness capability →
  `{{.McpNamespace}}/runtime.read`; otherwise do not call it.
- Ticket path, stem, or status unknown → `{{.McpNamespace}}/tickets.query`
  before native search; known path → read it directly. Include terminal
  inventory only when the question needs history.
- Local API documentation → `{{.McpNamespace}}/api.list`. External API
  question → official documentation for the exact library and version
  (scoped exploration when sources must be combined); cite it.
- Workflow knobs or delegation posture → `{{.SkillNamespace}}:lead-tune`.

### Notes and agenda

- Agenda (`{{.McpNamespace}}/agenda.set`): this session's state: a pending
  question, a next step, a finding the current work will consume. Restored
  with the key; cleared when the work ends.
- Note: a non-obvious fact a future session would otherwise re-derive, with
  no better home. Persists until erased.
- Note layer → the narrowest that reaches its readers: `worktree` by
  default; `clone` only if a session in another worktree would fail without
  it; `machine` only if a session in another project would.
- Worker-visible note → set `expose_to_workers: true` on
  `{{.McpNamespace}}/note.write` to inject a binding rule into every spawned
  worker's instructions (omitted writes `false`, including on overwrite).
- Spawned worker → writes no notes; puts the fact in its final report for
  the lead to write.
- Not notes: repository facts (the source tree), commit rationale
  (`## AI Context`), ticket state (the ticket).
- The ambient notes block lacks what you need → query notes.

### User alerts and alarms

- When the user needs attention while work continues or reaches a meaningful
  outcome, a top-level lead may call
  `{{.McpNamespace}}/session.call_user` with `urgency: "normal"` for ordinary
  attention or `urgency: "alarm"` for an urgent condition. Add a concise
  `title` and relevant `topic` when useful; include `alarm_id` only when
  responding to that specific one-shot alarm.
- For a `<ws:alarm-check>` turn, verify the condition against the full
  conversation and workspace state. Call
  `{{.McpNamespace}}/session.call_user` only when the condition is genuinely
  satisfied, and pass the matching `alarm_id` (required for one-shot
  disarm). If it is a false positive, reply briefly or stay quiet without
  calling `call_user`.
- Attach an optional one-shot `command` (`label`, `line`; optional `cwd`,
  `description`) to `{{.McpNamespace}}/session.call_user` only when the user's
  next step is one specific shell command for this alert that need not be kept
  afterwards. For a command the user will repeat, use
  `{{.McpNamespace}}/session.register_user_command`. Only an open hosted lead
  can attach `command`; a standalone lead can send text only, and passing
  `command` is refused. The alert shows the line and its working directory
  inline, and the user runs it once with a one-second press-and-hold. Do not
  wait for the run.
- The run stays available from the alert history until the originating lead
  closes or reopens. Reopening it from history is silent: no chime and no OS
  notification. After that the command shows unavailable or expired. Results
  follow `register_user_command`: a run that finishes within 10 seconds returns
  as a receipt on your next turn without waking an idle lead; a longer run
  becomes an ordinary exec job whose completion wakes an idle lead.

### User commands

- A user-command add request turn (a `ucmd-add` block), or the user asking for a one-click button for a repeated
  shell line → `{{.McpNamespace}}/session.register_user_command` (stable `id`,
  `label`, `line`; optional `description`, `prompt`, `cwd`). It is kept for this
  worktree and shown to the user as a command; withdraw it with
  `{{.McpNamespace}}/session.unregister_user_command`.

### Git

- `project_mode: plain` in this manual or the session state → the folder is
  not a Git repository: skip every branch, commit, merge, and worktree step
  (worktree-based and parallel mode included); edits and ticket moves stay on
  disk uncommitted. `{{.SkillNamespace}}:lead-review` and
  `{{.SkillNamespace}}:lead-ship` need Git: tell the user they are unsupported
  here, and that `git init` in the folder enables them while keeping its
  notes, tickets, and sessions. The rest of this section applies only to a
  Git repository.
- An operation has a {{.McpNamespace}} Git primitive → use it. Unsupported
  operation or read-only diagnosis → native Git.
- Branch integration (impl → parent, epic → review track) is lead-owned,
  through `{{.McpNamespace}}/git.merge`. Apply the project's release gate at
  its boundary. `review.watermark_mode` defaults to `require`: an
  over-threshold watermark instruction must be resolved before merging into
  the review track. `nudge` keeps advisory-only behavior; `off` is silent.
  A `review_watermark` refusal uses the ledger committed at the inspected
  track tip. Resolve it by one of these routes:
  - Run `{{.SkillNamespace}}:lead-review` over the reported range, commit
    its ledger stamp on the track, then retry.
  - Judge the reported counts, thresholds, frontier, and track together with
    the diff's size and context; when a fresh start is appropriate, propose
    a debt reset to the user. Explain that it accepts the range unreviewed,
    including for the release gate. On approval, call
    `{{.McpNamespace}}/review.stamp(base: <frontier>, head: <track tip>,
    verdict: "bootstrap", ref: "debt-reset")`, commit the ledger stamp on
    the track, then retry.
  - Only with explicit user approval for this one merge, retry with
    `watermark_override: true`, their reason in `reason`, and the refusal's
    `source_oid` / `target_oid` in `expected_source_oid` /
    `expected_target_oid`.
- Root `HEAD` is on an `impl/*` branch → it is the worker's until the lead
  restores it (the occupied-root banner names the parent branch); a commit or
  ticket move there lands on the worker's branch. Housekeeping meanwhile:
  1. `{{.McpNamespace}}/worktree.acquire(base: <parent branch>, profile:
     "housekeeping")` → a pooled ai-docs-only checkout of the parent branch,
     and the key to commit with there.
  2. Release it with `{{.McpNamespace}}/worktree.release(key: <that key>)`
     before anything checks the parent branch out elsewhere;
     `{{.McpNamespace}}/git.merge` into a branch still held there is refused.
- Every checkout comes from `{{.McpNamespace}}/worktree.acquire`, which names a
  profile from the resolved list below. Worker → `full`, unless a listed project
  profile describes the work: the builtin `housekeeping` materializes only
  `ai-docs`, so a worker there cannot build. A pooled worktree is reused only
  by an acquire naming the same profile.
- An acquire result carries `nudge` entries → relay each to the user.
  Removing one (`{{.McpNamespace}}/worktree.remove(path)`) is the
  user's call.
- Spawned agents (not leaf or read-only) acquire and release pooled
  worktrees themselves; nobody uses a raw `git worktree add` or the
  harness's native worktree switch. A child's turn-done report lists
  unreleased worktrees → reuse that child there, or release each with
  `{{.McpNamespace}}/worktree.release(path: <path>)`: the acquirer's parent
  or any ancestor lead may release by path; `force` stays root-lead-only.

### Worktree-based work mode

Only when the user asks (the housekeeping worktree above excepted):
- Per unit → resolve the target branch (for a ticket, with
  `{{.McpNamespace}}/git.resolve_impl_branch`), then either spawn the worker
  directly with `worktree: <destination>` or acquire that worktree and use
  the destination-bound key the acquisition returns. A key remains bound to
  the worktree where it was minted and is never rebound; handing an existing
  child another worktree without a destination-bound key cannot authorize ws
  writes there.
- Release that worktree before merging its branch, or when the unit ends
  unmerged.

#### Parallel mode

- Order units only by a strict dependency: `blocked-by:`, a prerequisite
  `related:` or `parent:`, or a body-stated need-first. Overlapping files
  never defer a unit; the merge step below checks interactions.
- For two or more finished, dependency-eligible branches with the same target,
  call `{{.McpNamespace}}/git.merge_plan` with `format: "json"`. If more than
  32 qualify, take up to 32 in dependency order with branch-name tie breaks,
  finish that batch, then plan the next against the advanced target. Keep the
  target and source snapshot OIDs. Replan the affected remaining branches
  when a tip moves outside the expected sequence or a conflict fix changes
  a source. Surface planner errors for diagnosis.
- Land the clean wave in order through `{{.McpNamespace}}/git.merge` on
  the planned target, applying the normal merge and release guards. Before
  each landing on a target that earlier merges moved, inspect what the
  branch adds on top of those merges, name interactions, and delegate their
  resolution. Use applicable target and pairwise overlap hints to focus
  semantic checks and tests. Resolve a conflicted target or checkout ownership
  blocker before the next target write. The watermark gate counts the
  track tip before each merge: an earlier landing can reach the threshold
  and stop a clean wave partway. On `review_watermark`, stop the wave and
  take a branch-integration recovery route above before continuing; do not
  replan around the refusal.
- When a wave lands, replan the remaining branches against the real target.
  Land each new clean wave and replan until the wave is empty. Delegate
  conflict clusters through `{{.SkillNamespace}}:lead-delegate`. Run clusters
  together only when every pair is mutually listed in `parallel_safe_with`.
  Give each delegate its branches, the target branch and latest planned
  target OID, conflict paths, and affected verification. Use the pooled
  `full` worktree and its bound key for branch-side repairs. Work serially
  within each cluster in the recommended order.
- Delegates check the repaired branches with the planner against the named
  target and run affected tests. Completion requires the assigned target OID,
  every repaired branch in the clean wave, and passing tests. If the target
  moved, report the observed OID and branch tips for the lead to replan.
  Delegates report repaired tips and release their checkouts before integration.
  The lead replans the repaired candidates against the current target and
  lands them serially through `{{.McpNamespace}}/git.merge`. Report landed
  commits, resolved conflicts and tests, skips, and unresolved semantic
  decisions with evidence.
- For a single finished branch or a runtime without the planner, use the
  serial procedure. When earlier merges moved the target, diff it against
  the tree printed by
  `git -c merge.directoryRenames=false merge-tree --write-tree <target> <branch>`.
  The option matches `{{.McpNamespace}}/git.merge` for emptied status
  directories. An interaction or conflict goes to
  `{{.SkillNamespace}}:lead-delegate` for resolution and affected verification.
