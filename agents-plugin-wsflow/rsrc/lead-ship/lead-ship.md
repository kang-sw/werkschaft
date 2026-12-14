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
`release-boundary: present`; otherwise go to **Execute**. Resolve the
review-track tip to the candidate SHA before starting a review.

1. Follow-ups, before any review:
   `{{.McpNamespace}}/git.followups(category: "review", min_level: "minor",
   range: <start>..HEAD)`.
   - `<start>`: no later than just before the previous release's own gate,
     so the follow-ups that gate accepted are inside. No identifiable
     previous release → omit `range`.
   - Show the result to the user; it never blocks.
   - Each `important` or `critical` item, re-checked against HEAD: still
     valid → stays open; fixed or its target gone → resolve it by its id in
     `resolves`: on the commit this ship makes before publishing (hand the
     ids to the handler), or, when the ship makes none, on a `chore(review)`
     commit made now so the review below covers it.
   - `minor` items → listed only.
2. `{{.McpNamespace}}/review.marker(format: json)` → read `found`,
   `open_claims`, and `pending_fix_heads` first.
   Never infer emptiness from a rev-list count: an empty head in
   `git rev-list --count <head>..HEAD` resolves to `HEAD` and reports `0`.
   If `open_claims` is non-empty, wait for active claimed sweeps to finish
   (or resolve stalled claims per `{{.SkillNamespace}}:lead-review`
   `### Immediate sweep`) and re-read `review.marker(format: json)` before
   proceeding.
3. `found: false` → all history is unreviewed; stop for the user's choice:
   - bootstrap → `review.marker(bootstrap: true)` accepts it as unreviewed;
     proceed.
   - review → ask for an explicit base, then
     `{{.SkillNamespace}}:lead-review` in release-gate mode over
     `<base>..<candidate SHA>` (stamping clearing verdicts only, never
     `claimed`).
   - neither → stop.
4. Before relying on an existing `concern` in the proposed release, including
   one preceding a later clearing stamp, check its recorded dispositions and
   known findings and ask once about any unclear release disposition; commits
   with unresolved findings stay ineligible even past the ledger frontier.
   With a usable frontier and `open_claims` empty, review any remaining range
   from the frontier head to the candidate SHA in release-gate mode (stamping
   clearing verdicts only, never `claimed`).
   The folded frontier head is a standalone eligible cut **only when
   `pending_fix_heads` is empty** (any listed repair commit `M` sits ahead of
   the frontier, so the gate must clear through every `M` before cutting).
   When the remaining range is empty and `pending_fix_heads` is empty, the
   frontier is the eligible cut; if review finds no later cut, the frontier
   stays an earlier option only when `pending_fix_heads` is empty (else
   `none`).
5. Pin the eligible cut SHA from the terminal review result; a full cut clears
   the candidate. A cut-point release's cut must advance the release target; an
   earlier eligible cut requires the configured cut-point flow. At a blocked
   stop, present the eligible earlier cut if any, a revised repair scope for
   explicit approval, or a hold. An explicit gate override, including a step-3
   bootstrap, stays separate from the verdict and pins the review-track tip at
   override time.
6. The gate calls no `review.stamp`. The marker moves only through the step-3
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
   Resolves: <follow-up ids> | none. Lead steps: <step names> | none.
   Lead results: <step>: <result> | none.
   ```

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
     for a cut-point release. Wait for explicit approval, then send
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
