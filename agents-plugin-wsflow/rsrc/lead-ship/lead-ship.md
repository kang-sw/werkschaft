---
kind: print
---

# Ship

Release a configured project. The release gate and the Final Gate approval
(the user's publish confirmation for one exact release head) stay with you
and the user. A `ship-handler` release sublead runs the release from the
config, delegating its fixes and release prose, stops at the Final Gate, then
publishes and runs post-ship once you relay approval.

## Config

- `ai-docs/ship/<proj>.md` (committed, public targets) and
  `ai-docs/ship/<proj>.local.md` (gitignored, private targets); the local
  file wins when both exist.
- Named project → load that pair, or stop with an error.
- No argument → a single config loads; several → ask which; none → follow
  `{{.McpNamespace}}/playbook.read(name: "ship-config")` first.
- The config is the only source of steps. The one addition is the release
  gate below, which runs per `AGENTS.md` whatever the config lists.
- A `## Release Branch` section → every gated release is a cut-point
  release: it ships the review frontier head (the cut point) through a
  release branch while the review track keeps taking merges. Gate not
  applied → the cut point is the review-track tip. No section → the release
  promotes the review-track tip.
- The config's steps say where the release branch is checked out; a step
  that names no place runs in the current checkout.

## Release gate

Runs when the project's `AGENTS.md` `### Review Policy` declares
`release-boundary: present`; otherwise go to **Execute** with
`Follow-ups: none`. Resolve the review-track tip to the candidate SHA before
starting a review.

1. `{{.McpNamespace}}/review.marker(format: json, candidate: <candidate SHA>)`
   → read `found` and `open_claims` first; take the unreviewed count and the
   cut only from its `unreviewed_count` and `eligible_cut`, never from a
   rev-list of your own. If `open_claims` is non-empty, wait for active
   claimed sweeps to finish (or resolve stalled claims per
   `{{.SkillNamespace}}:lead-review` `### Immediate sweep`) and re-read.
2. `found: false` → all `unreviewed_count` commits are unreviewed; stop for
   the user's choice:
   - bootstrap → `review.marker(bootstrap: true)` accepts them as
     unreviewed; proceed.
   - review → ask for an explicit base, then
     `{{.SkillNamespace}}:lead-review` in release-gate mode over
     `<base>..<candidate SHA>` (stamping clearing verdicts only, never
     `claimed`).
   - neither → stop.
3. Before relying on an existing `concern` in the proposed release, including
   one preceding a later clearing stamp, check its recorded dispositions and
   known findings and ask once about any unclear release disposition; commits
   with unresolved findings stay ineligible, so narrow the cut below them.
   With `found: true` and `unreviewed_count` above 0, review
   `<frontier head>..<candidate SHA>` in release-gate mode (stamping clearing
   verdicts only, never `claimed`).
4. After any review, re-read the marker with the same `candidate` and pin its
   `eligible_cut`, narrowed per step 3; absent → `Cut point: none`. A full
   cut clears the candidate. A cut-point release's cut must advance the
   release target; an earlier eligible cut requires the configured cut-point
   flow. At a blocked stop, present the eligible earlier cut if any, a
   revised repair scope for explicit approval, or a hold. An explicit gate
   override, including a step-2 bootstrap, stays separate from the verdict
   and pins the review-track tip at override time.
5. The gate calls no `review.stamp`. The marker moves only through the step-2
   bootstrap and lead-review; any other override leaves it where it was.

## Execute

1. Render `{{.McpNamespace}}/playbook.render(name: "ship-handler",
   session_key: <your key>)` (`ship-handler:<size>` overrides the tier).
   This sublead playbook is excluded from `agent.spawn_playbook`; always
   use the explicit render.

   <!-- ws:hosted-only:start -->
   Launch `{{.McpNamespace}}/agent.spawn(tier: <returned tier>, authority:
   "workdir-write", system_prompt_path: <rendered-path>, prompt: <task block below>)`.
   <!-- ws:hosted-only:end -->

   Native: launch per the workflow manual's `### Spawning helpers`, starting
   the prompt with `Read <rendered-path> as your system prompt.`

   ```text
   Config: <path>. Pinned gate SHA: <sha> | none. Cut point: <sha> | none.
   Follow-ups: <start>..<end> | <end> | none. Lead steps: <step names> | none.
   Lead results: <step>: <result> | none.
   ```

   `Follow-ups:` is `none` when the gate did not run. Otherwise `<end>` is
   the pinned `Cut point:`, else the candidate SHA (the pinned review-track
   tip on an override), so follow-ups this gate's review accepted wait for
   the next gate; `<start>` is no later than just before the previous
   release's own gate, and with none identifiable pass the bare `<end>`.

   `Lead steps:` names config steps needing a capability or authority only
   you hold that the config does not already mark `**Lead:**`. Settle any
   Lead-owned steps you can before launch (such as a recorded user choice)
   and pass them as `Lead results:`.
2. Continue the same handler on every return; never spawn a new one while it
   can continue. Hosted: `{{.McpNamespace}}/mailbox.send` to its address;
   native: continue the same subagent.
   - `blocked` at a Lead step → run the named step per the config; at a
     handoff → run, land, or forward the handoff as the config asks. Send the
     result so the handler continues.
   - `ask-user` at the Final Gate → for a gated release, first compare its
     `<release-head>` with the pinned SHA and review any post-cut source or
     behavior delta, including integration conflict resolutions, before
     declaring the publish SHA. For every release, confirm version, tag,
     publish targets and SHA with the user, plus the cut and release branch
     for a cut-point release, and show the handler's follow-up result. Wait
     for explicit approval, then send
     `Approved: <release-head SHA>; scope: <publish sequence>`, using the
     sequence the handler listed.
   - Other `ask-user` → ask the user and relay the answer.
   - Head moved after approval → repeat the delta review and approval for
     the new SHA.
3. Lead-only publish fallback: when the config marks a Promote, Publish,
   tag-push, or Post-ship step `**Lead:**`, or you list it in `Lead steps:`,
   the handler stops `blocked` there. Run it per the config: re-check that
   the release source tip equals the approved SHA right before promotion;
   moved → stop, review the delta, and get approval for the new SHA. A
   cut-point release uses the config's Promote at the approved SHA. Push the
   tag when the config's Tag asks; a cut-point release's Post-ship runs
   Merge back. Send the result so the handler continues.
4. Relaunch only when the same handler cannot continue (native flow ended,
   daemon restart, lost handle). Add `Resume:` from the last report's
   `resume:` field. For a usable unreleased release checkout, render with
   `root_override` and launch with `worktree` set to that checkout. If it
   is unusable, release it with `{{.McpNamespace}}/worktree.release(path: ...)`,
   keep the release branch, and relaunch from your checkout with checkout
   `none` in `Resume:`. An approval never carries over: re-relay it for the
   exact current head.

## Stops

Stop for the release-gate decision, the Final Gate approval for the exact
release head, and any other push of a tag or branch, except the non-target
staging pushes a config declares before its Final Gate, which `ship-handler`
runs.

## Output

What shipped: version, tag, targets, a cut-point release's cut point,
deviations. Config and version files in English.
