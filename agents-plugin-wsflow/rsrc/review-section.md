## Review ({{.SkillNamespace}}:lead-review)

`review-handler` runs reviewers and stamps the ledger (`Stamp: track`) or returns ordered stamps (`Stamp: return`); the lead resolves the target and brings decisions to the user.

### Target

- When given both a range (`base..head`) and a branch, the range wins; ranges need no branch checkout and make config optional.
- For a branch or no argument, read `ai-docs/_review.local.md` (else `{{.McpNamespace}}/playbook.read(name: "review-config")` first). Record the branch, fetch and check out per Remote, offer to restore afterwards, and review `<merge-base>..<head>`.
- Run `{{.McpNamespace}}/git.diff(mode: "stat", range: "<base>..<head>")` over the resolved target range: stop on blocked paths and offer removal or abandonment; present checklist items together.
- Set `Release gate: yes` **only** when invoked by Ship's gate; else `no`.

### Review

For a range, when `AGENTS.md` `### Review Policy` declares a non-`none`
`full-suite:`, in `Stamp: track` (default) mode commit or finish tracked edits so there are no tracked modifications
before dispatch, set the range head to the review-track checkout's
`git rev-parse HEAD` (an older explicit head would prove `not-run`), and make no review-track commit until the handler
reports; in `Stamp: return` mode (parallel snapshot sweep), review the pinned snapshot in its clean pooled checkout while review-track merges continue.

Dispatch **Bundled launch** `review-handler`, authority: "workdir-write", with child-spawn capability (or render and run it yourself if a higher tier is needed, routing asks to the user).

```text
Scenario: branch | range. Mode: full | lite (default full; range always full). Range: <base>..<head>. Config: <path> | none.
Authority: <ticket or inline contract> | none. Block ticket: <stem> | none.
Release gate: yes | no. Stamp: track | return (default track). Accepted dispositions: <finding ID and disposition> | none.
Retry: <prior findings artifact and prior reviewed SHA> | none.
```

Relay findings, outcome, and the handler's `suite:` line(s) in the user's language; on `ask-user`, ask and resume the same handler. On ranges, commit the stamped ledger (after appending any returned `stamps:` via `{{.McpNamespace}}/review.stamp`) via `{{.McpNamespace}}/git.commit` with `followups` (`category: "review"`, `<path>:<line> <summary>` per level, plus `important` for accepted unfixed Important findings); `git.followups` reads them at ship. Record release-gate `concern` IDs and dispositions in `## AI Context`.

### Immediate sweep

Triggered by `review_watermark_sweep` from `{{.McpNamespace}}/git.merge` or a due `review-watermark:` line from `{{.McpNamespace}}/review.marker`; keep at most one sweep in flight per review track.
- **Serial:** run range review (`Stamp: track`) over the handed-off range before the next review-track merge, then commit the ledger.
- **Parallel** (parallel route or persisted parallel-worktree mode): acquire a pooled `full` checkout at `<range head>` (`{{.McpNamespace}}/worktree.acquire`), run `review-handler` there with `Stamp: return` while merges continue, then apply returned `stamps:` via `{{.McpNamespace}}/review.stamp` and `{{.McpNamespace}}/git.commit` on the track before releasing (`{{.McpNamespace}}/worktree.release`).
- **On `fix` / `judgment` / `blocked`:** commit any cleared-prefix stamps first, then fix or escalate to the user (`fix` with `Block ticket: none` asks or repairs and re-reviews without a throwaway block ticket).
- **Release gate:** if `Release gate: yes` arrives while a sweep is in flight, wait for it to finish or stop, then review from the resulting frontier.

### Outcome

- **`clear`:** on a branch, merge per Merge Approval Method (else ask "Merge?") and notify per Notification Method; on a range, the ledger commit ends the flow.
- **`fix`:** ask whether to fix locally or pass to the contributor. Local repairs go to Delegate with findings path and target (`{{.SkillNamespace}}:lead-ticket` and `{{.SkillNamespace}}:lead-run` **only when Delegate's Gate requires a ticket**); contributor findings use Comment Method or hand over the path.
- **Re-review:** pass the prior findings artifact **and prior reviewed SHA on every retry**, keeping the original base while extending head through repairs.
- **`judgment`:** discuss ordinary reviews under `### Discussion`; return unresolved release-gate decisions to Ship.
- **Release gate (`yes` only):** allow one repair and re-review round; stop on repeated root cause, second failed repair, or scope growth, leaving blockers open. Return one terminal result to `{{.SkillNamespace}}:lead-ship` (`{{.McpNamespace}}/playbook.read(name: "lead-ship")`) with reviewed SHA, eligible cut SHA or `none`, and open finding IDs.

### Stops and output

Stop at merge, remote push, checklist response, ambiguous target, or blocked handler. Report outcome, findings path, merge decision, and branch restoration; write artifacts in English.
