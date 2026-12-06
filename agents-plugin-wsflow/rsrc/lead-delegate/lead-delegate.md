---
kind: print
---

# Delegate

Hand a bounded task to a native executor and carry it through follow-ups.

## Gate

Apply before dispatch, and again when scope changes.

- Outcome settled and files nameable up front → delegate.
- Any of these → capture a ticket through {{.SkillNamespace}}:lead-ticket,
  then {{.SkillNamespace}}:lead-run:
  - a decision is still open
  - new structure: a type, exported symbol, module, or external contract
  - the work spans phases or outlives this session
  - the scope cannot be named up front
- A ticket already owns the work → {{.SkillNamespace}}:lead-run. Exception: a
  trivial `todo/` or `ready/` ticket with a bounded 1–2-file change, no open
  decision or new structure, and zero design or compatibility risk → propose
  {{.SkillNamespace}}:lead-delegate instead; on the user's yes, delegate it
  and close the ticket with `{{.McpNamespace}}/tickets.close`, citing the
  commit.
- A local repair of {{.SkillNamespace}}:lead-review findings → this gate.
- Needing review is no reason for a ticket: review follows the commit. With a
  `review-track` in the project's `AGENTS.md` `### Review Policy`, its sweep
  covers the commits; otherwise offer {{.SkillNamespace}}:lead-review once
  the executor returns.

## Assignment

- Give: outcome, input paths, permitted actions within the user's existing
  authorization, verification, and the boundary at which to return.
- Give settled constraints; keep this conversation's decisions with you.
- Size: the workflow manual's tier rule.
- Command execution → `ops-runner`: builds, tests, linters, generated
  assets, named service or environment restarts, and git inspection. This
  includes committing or non-force pushing command-produced output when
  the assignment asks.

  <!-- ws:hosted-only:start -->
  For hosted command delegation when current discovery advertises the tool,
  call `{{.McpNamespace}}/agent.spawn_playbook(playbook: "ops-runner[:<size>]",
  session_key: <your key>, authority: "workdir-write", prompt: <assignment>)`.
  On a capability miss use the workflow manual's bundled launch fallback,
  passing `authority: "workdir-write"` explicitly on `agent.spawn`.
  <!-- ws:hosted-only:end -->

  For native command delegation or the hosted fallback, call
  `{{.McpNamespace}}/playbook.render(name: "ops-runner[:<size>]",
  session_key: <your key>)` and use the manual's explicit render launch
  path. Launch a native subagent with the host's write-capable permissions
  for the checkout.
- Hand edits of source, tests, mechanical docs, or configuration → explicitly
  render `delegate-implementer` using
  `{{.McpNamespace}}/playbook.render(name: "delegate-implementer:<size>")`
  with your `session_key` and hidden
  `context: {plan_stem: <short kebab-case task name>}`. For a leaf whose
  primary deliverable is UI, visual, or interactive behavior (including a
  mixed leaf where that behavior dominates), name the `design` group:
  `delegate-implementer:design:<size>`. Keep logic, backend, and data work
  on the default group. When the executor
  commits in another checkout, pass it as `root_override` and use the same
  `worktree` on hosted spawn. Use the manual's explicit render launch
  path with the returned prompt, `recommended-tier:` passed as returned,
  and `recommended-model:` / `recommended-reasoning-effort:` where the spawn
  idiom takes a model. Write the reserved plan first as described below.
- Bounded reader-facing prose → `prose-writer[:<size>]` via the manual's
  bundled launch with write authority. Split mixed code-and-prose tasks:
  code first (`delegate-implementer`), then prose against the landed change.
- Anything else → `delegate-report`. For evidence gathering, require
  sources and material gaps in the assignment.

  <!-- ws:hosted-only:start -->
  For hosted report delegation when current discovery advertises the tool,
  call `{{.McpNamespace}}/agent.spawn_playbook(playbook: "delegate-report:<size>",
  session_key: <your key>, authority: <assignment authority>, prompt: <assignment>)`.
  Choose the size explicitly. On a capability miss use the workflow manual's
  bundled launch fallback.
  <!-- ws:hosted-only:end -->

  For native report delegation or the hosted fallback, call
  `{{.McpNamespace}}/playbook.render(name: "delegate-report:<size>",
  session_key: <your key>)` and use the returned
  prompt and bindings with the manual's explicit render launch path.
- `project_mode: plain` (the folder is not a Git repository) → the
  assignment says so: the executor verifies and reports its changed paths
  without branching or committing, and you offer no
  {{.SkillNamespace}}:lead-review afterwards.
- The render returned a `plan-path:` line → write the brief into that file
  before spawning. Never edit it after; later instructions go in messages.
  No executor commits it (not spawned, stopped, failed) → delete it.

## Continuity

- New assignment or independent judgment → fresh agent.
- Follow-up on the same assignment → same agent.
- Keep label, handle, purpose, state, last result, and next instruction
  through compaction.
- Handle lost → fresh agent with those, stated as a replacement.

## Return

The executor ends with the `delegate-report` block.

- `done` → check `result` against the assignment; corrections go to the
  same agent.
- `blocked` or `ask-user` → relay `tell_user` and `ask` to the user; send
  the answer to the same agent.
- Broader scope reported → capture a ticket carrying the brief; never widen
  the assignment.
