---
kind: print
---

# Ship

Release a configured project. The gate and the publish decision stay with
you and the user; a `ship-handler` worker runs the mechanical steps.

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
2. `{{.McpNamespace}}/review.marker(format: json)` → read `found` first.
   Never infer emptiness from a rev-list count: an empty head in
   `git rev-list --count <head>..HEAD` resolves to `HEAD` and reports `0`.
3. `found: false` → all history is unreviewed; stop for the user's choice:
   - bootstrap → `review.marker(bootstrap: true)` accepts it as unreviewed;
     proceed.
   - review → ask for an explicit base, then
     `{{.SkillNamespace}}:lead-review` in release-gate mode over
     `<base>..<candidate SHA>`.
   - neither → stop.
4. Before relying on an existing `concern` in the proposed release, including
   one preceding a later clearing stamp, check its recorded dispositions and
   known findings and ask once about any unclear release disposition; commits
   with unresolved findings stay ineligible even past the ledger frontier.
   With a usable frontier, review any remaining range from the frontier head to
   the candidate SHA in release-gate mode. An empty range makes the frontier the
   eligible cut; if review finds no later cut, the frontier stays an earlier
   option.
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

1. Spawn a ship handler with the task block below.

   <!-- ws:hosted-only:start -->
   When current discovery advertises the tool, call
   `{{.McpNamespace}}/agent.spawn_playbook(playbook: "ship-handler",
   session_key: <your key>, authority: "workdir-write", prompt: <task block>)`.
   On a capability miss use the workflow manual's bundled launch fallback.
   <!-- ws:hosted-only:end -->

   For native delegation or the hosted fallback, call
   `{{.McpNamespace}}/playbook.render(name: "ship-handler", session_key:
   <your key>)` and launch per the workflow manual's `### Spawning helpers`.

   ```text
   Config: <path>. Pinned gate SHA: <sha> | none. Cut point: <sha> | none.
   Resolves: <follow-up ids> | none. Lead steps: <step names> | none.
   ```

   It runs the config's non-publish steps and returns version, tag, and each command's exit status and verification summary. `blocked` on a step that needs a
   capability only you hold, such as a lead-only tool → run that step, send
   its output to the same agent, and it continues from there.
   List any reader-facing release prose step in `Lead steps:`; when `blocked`
   there, run `prose-writer` in the release checkout (`authority: "workdir-write"`)
   and return the result to resume the handler.
2. For a gated release, compare the prepared head with the pinned SHA. Review
   any post-cut source or behavior delta, including integration conflict
   resolutions, before declaring the publish SHA. Confirm the version, tag,
   publish targets and SHA with the user, plus the cut and release branch
   for a cut-point release. Wait for explicit approval.
3. Publish per the config. Re-check the prepared source branch tip right
   before promotion. If it moved, stop and review the delta and obtain
   approval for the new publish SHA. For a cut-point release use the
   config's Promote step at the confirmed SHA.
4. Push the tag when the config's `Tag` section asks; the step-2
   confirmation covers that push. Run the post-ship steps; a cut-point
   release runs the config's Merge back.

## Stops

The release-gate decision; the publish confirmation; any other push of a tag
or branch.

## Output

What shipped: version, tag, targets, a cut-point release's cut point,
deviations. Config and version files in English.
