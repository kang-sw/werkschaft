## Review ({{.SkillNamespace}}:lead-review)

`review-handler` runs reviewers and stamps the ledger (`Stamp: track`) or returns ordered stamps (`Stamp: return`); the lead resolves the target and brings decisions to the user. Range reviews honor explicit mandatory full coverage first; otherwise auto-exclude pure internal-document units, then route remaining code lenses from `Pre-Review:` receipts and supported ancestry while declared `full-suite:` runs independently. Default review routing is governed by `review-router:small` and layered `review.rules.<slot>` rules, adjustable per scope (`session`/`project`/`repo`/`global`) via `{{.SkillNamespace}}:lead-tune` (`{{.McpNamespace}}/config.tune`).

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

Preserve any caller or user mandatory full-coverage request (such as emergency hotfix exit reconciliation or named integration changes) via `Mandatory full: yes` and the requested scope in `Authority:`. Otherwise pure internal-document units need no receipt, eligible receipts skip or narrow code review to integration, and code-bearing unsupported ancestry falls back to four lenses; declared `full-suite:` and complete mandatory coverage remain required to clear.

Dispatch **Bundled launch** `review-handler`, authority: "workdir-write", with child-spawn capability (or render and run it yourself if a higher tier is needed, routing asks to the user).

```text
Scenario: branch | range. Mode: full | lite (default full; range always full). Mandatory full: yes | no (default no). Escalated lenses: all | correctness | performance | correctness, performance | none (default none; branch escalation only). Range: <base>..<head>. Config: <path> | none.
Authority: <ticket or inline contract> | none. Block ticket: <stem> | none.
Release gate: yes | no. Stamp: track | return (default track). Accepted dispositions: <finding ID and disposition> | none.
Retry: <prior findings artifact and prior reviewed SHA or repair range> | none.
```

For a branch escalation, copy the caller's `escalated_lenses:` value into `Escalated lenses:` (`all` when an `escalation:` signal is present without that field); `all` expands to `correctness`, `fit`, `test`, and `performance` at `:large`, and `review-handler` owns selective coverage for named lenses.

Relay findings, outcome, and the handler's `suite:` line(s) in the user's language; on `ask-user`, ask and resume the same handler. On ranges, commit the stamped ledger (after appending any returned `stamps:` via `{{.McpNamespace}}/review.stamp`) via `{{.McpNamespace}}/git.commit` with `followups` (`category: "review"`, `<path>:<line> <summary>` per level, plus `important` for accepted unfixed Important findings); `git.followups` reads them at ship. Record release-gate `concern` IDs and dispositions in `## AI Context`. Only immediate sweeps stamp `claimed`; ordinary and release-gate range reviews stamp clearing verdicts only.

### Immediate sweep

When `{{.McpNamespace}}/git.merge` signals `review_watermark_sweep` or `{{.McpNamespace}}/review.marker` reports due, dispatch a sweep over `<claimed_head>..<head>` (or from the frontier head when `claimed_head` is unset) whenever due — including while earlier claimed sweeps still run:
1. **Claim:** on the review track, record `{{.McpNamespace}}/review.stamp(base: <base>, head: <orig>, verdict: "claimed")` and commit the ledger so `claimed_head` advances immediately while the release frontier stays at `<base>` (allowing disjoint parallel sweeps without overlap).
2. **Review:** in parallel/worktree mode, run `review-handler` in a pooled `full` checkout pinned to `<orig>` with `Stamp: return` while review-track merges continue; apply returned stamps on the review track via `{{.McpNamespace}}/review.stamp`, commit the ledger, and release the worktree and scratch branch. In serial mode, use the current checkout with `Stamp: track` and wait before the next review-track merge.
3. **Repair and close:** on findings, own bounded in-envelope repairs autonomously without asking first, capped at one autonomous round (record deferred out-of-envelope items as followups rather than looping): repair on a normal `impl/<track>/*` branch, run targeted repair-diff re-review over `<repair-base>..<fix-head>` (`Scenario: branch`, `Retry:` with the prior findings artifact, and actual `Mode: full | lite`), and merge repair commit `M` onto the review track via `{{.McpNamespace}}/git.merge` only after a `clear` re-review with complete mandatory coverage — passing `pre_review: full | lite` matching that mode if `git.merge` exposes it and re-review covered all merged repair work (omit if unexposed, partial, superseded, or unknown; if blockers remain, leave the slice open and escalate). Close the slice on the review track — stamp `<base>..<M>: pass` if `M`'s first parent is `<orig>` (no intervening review-track commits), else `<base>..<orig>: pass` with `ref: "fix:<M>"` (full 40-hex SHA) — only after any declared `full-suite:` passes at that exact stamp end SHA (if missing for that SHA, run it via `ops-runner` per `review-handler`'s range-suite rules). Close a blocked slice the same way after its repair merges rather than re-claiming. Escalate design/policy calls, large changes, out-of-envelope spec/resilience calls, or hard failures to the user.
4. **Stalled claims:** an `open_claims` entry from `{{.McpNamespace}}/review.marker(format: json)` is stalled when you have no live `review-handler` covering it (e.g., after compaction, host handoff, or an exit without a stamp — never by elapsed time). Re-dispatch `review-handler` once over the same `<base>..<orig>` (re-stamping the identical `claimed` line is an idempotent no-op); if re-dispatch is impossible or fails again, escalate to the user. Before a release-gate review, wait for or resolve any `open_claims`.

### Outcome

- **`clear`:** on a branch, merge per Merge Approval Method (else ask "Merge?") and notify per Notification Method; on a range, the ledger commit ends the flow.
- **`fix`:**
  - *Ordinary review:* ask whether to fix locally or pass to the contributor. Local repairs go to Delegate with findings path and target (`{{.SkillNamespace}}:lead-ticket` and `{{.SkillNamespace}}:lead-run` **only when Delegate's Gate requires a ticket**); contributor findings use Comment Method or hand over the path.
  - *Immediate sweep:* own bounded in-envelope repairs autonomously per `### Immediate sweep` without asking, capped at one autonomous round; escalate design/policy calls, large changes, out-of-envelope spec/resilience calls, or hard failures.
- **Re-review:** for ordinary repairs on an `impl/<track>/*` branch (including range/sweep repairs), inspect only the repair diff via targeted repair-diff re-review over only `<repair-base>..<fix-head>` (`Scenario: branch`, `Retry:` with the prior findings artifact, actual `Mode: full | lite`, and—when retrying a branch escalation—the same `Escalated lenses:` value on each retry so it preserves the selected lens set rather than reverting to `none`, never swallowing unrelated review-track merges); keep the original base while extending head only when re-reviewing a single branch PR itself, and do not globally expand ordinary or range retries. After a branch-escalation repair re-review clears, obtain uncapped `:large` clearance of the preserved selected lens set over the exact final candidate range `<base>..<head>` from the original candidate base through the final head before merge, including after repairs (reusing exact-final-range clearance evidence only when identical).
- **`judgment`:** discuss ordinary reviews under `### Discussion`; return unresolved release-gate decisions to Ship.
- **Release gate (`yes` only):** allow one repair and re-review round; stop on repeated root cause, second failed repair, or scope growth, leaving blockers open. Return one terminal result to `{{.SkillNamespace}}:lead-ship` (`{{.McpNamespace}}/playbook.read(name: "lead-ship")`) with reviewed SHA, eligible cut SHA (the fully cleared `HEAD`, or the folded frontier head from `{{.McpNamespace}}/review.marker(format: json)` only when `pending_fix_heads` is empty, else `none`), and open finding IDs.

### Stops and output

Stop at merge, remote push, checklist response, ambiguous target, or blocked handler. Report outcome, findings path, merge decision, and branch restoration; write artifacts in English.
