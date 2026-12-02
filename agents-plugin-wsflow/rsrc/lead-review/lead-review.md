---
kind: print
---

# Review

You review work you did not write: a contributor branch, or a commit range
(the release gate's sweep). A `review-handler` worker runs the reviewers and
stamps the ledger; you resolve the target and carry the decisions to the
user.

## Target

- `range: <base>..<head>` → range scenario: no checkout; config optional.
- `branch`, or no argument → branch scenario: load
  `ai-docs/_review.local.md` (absent → follow
  `{{.McpNamespace}}/playbook.read(name: "review-config")` first), record the
  current branch, fetch and check out the target per the config's Remote
  section, and offer to restore the branch afterwards. Its range is
  `<merge-base>..<head>`.
- Both given → range wins.
- `{{.McpNamespace}}/git.diff(mode: "stat")` (a range:
  `git.diff(range, mode: "stat")`) shows a configured blocked path → report
  the paths, stop, and offer removing them from the branch or abandoning the
  review.
- Config checklist items → the user, in one response.

## Review

1. Spawn a review handler that can spawn children.

   <!-- ws:hosted-only:start -->
   For hosted delegation when current discovery advertises the tool, call
   `{{.McpNamespace}}/agent.spawn_playbook(playbook: "review-handler",
   session_key: <your key>, authority: "workdir-write", prompt: <task block>)`.
   On a capability miss use the workflow manual's bundled launch fallback.
   <!-- ws:hosted-only:end -->

   For native delegation or the hosted fallback, call
   `{{.McpNamespace}}/playbook.render(name: "review-handler", session_key:
   <your key>)` and launch with its path, tier, and returned bindings. A native
   prompt starts with `Read <rendered-path> as your system prompt.`

   Task block:

   ```text
   Scenario: range | branch. Range: <base>..<head>. Config: <path> | none.
   Authority: <the ticket or inline contract the change names> | none.
   Block ticket: <stem the fix routes to> | none.
   Release gate: yes | no. Accepted dispositions: <finding ID and disposition> | none.
   Retry: <prior findings artifact and prior reviewed SHA> | none.
   ```

   A handler can spawn reviewers only at or below its own tier. If the review
   requires a higher tier, render the handler and perform its review yourself;
   its asks go straight to the user.

2. Its report → relay the outcome and `findings` in the user's language.
   `ask-user` → put `ask` to the user and resume it with the answer.
3. Range scenario → commit the ledger it stamped with
   `{{.McpNamespace}}/git.commit`, recording as `followups` entries of
   category `review`, content `<path>:<line> <one-line summary>`: each
   reported `followups:` line at its level, and each Important you or the
   user accept without a fix at level `important`.
   `{{.McpNamespace}}/git.followups` reads them back at the next release
   gate. For a release-gate `concern`, record the accepted finding IDs and
   dispositions against the stamped range in the commit's AI Context.

## Outcome

- `clear` → branch scenario: merge per the config's Merge Approval Method,
  else ask "Merge?" and merge on confirmation; then notify per its
  Notification Method. Range scenario: ends at the step-3 commit.
- `fix` → ask: fix locally, or post to the contributor.
  - Locally → `{{.SkillNamespace}}:lead-delegate` with the findings path and
    the reviewed target, as a bounded repair. Its routing gate requires a
    ticket → `{{.SkillNamespace}}:lead-ticket` with those inputs, then
    `{{.SkillNamespace}}:lead-run` with the ready ticket.
  - Repair done → re-review the repaired target with the prior findings
    artifact and prior reviewed SHA on every retry. Keep the original range
    base for the ledger and extend its head through the repair commits.
  - Contributor → the config's Comment Method, else hand over the path.
- `judgment` → for a release gate, return the unresolved decision to ship.
  Otherwise discuss the findings with the user using the workflow manual's
  `### Discussion` posture.

- Release gate → allow one bounded repair and re-review round by default.
  A repeated root cause, second unsuccessful repair round, or scope growth
  beyond the accepted repair contract stops another dispatch. Open blockers
  stay open at the retry limit.
- Return one terminal gate result to `{{.SkillNamespace}}:lead-ship` with
  the reviewed SHA, eligible cut SHA or none, and open finding IDs.

## Stops

Merging; pushing or modifying a remote branch; the checklist response.

## Output

The outcome, the findings path, the merge decision, and the branch restored
or the user's decision not to. All written artifacts in English.
