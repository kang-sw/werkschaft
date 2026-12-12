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

An official immediate sweep is a range review whose stamps advance the ledger frontier, triggered by a `review_watermark_sweep` handoff from `{{.McpNamespace}}/git.merge` or a due `review-watermark:` line from `{{.McpNamespace}}/review.marker`.

- **Slot and visibility:** run at most one official immediate sweep per review track. Record the in-flight sweep (range, mode, start) on the whiteboard via `{{.McpNamespace}}/whiteboard.update` (status visibility, not an escalation; if `whiteboard.update` is unavailable, keep the in-flight record in the agenda instead), and clear that record when the sweep's stamp commits or when the user resolves or abandons its stop. Handoffs arriving while one is in flight launch nothing and are not recorded as pending. A stop on a still-due range holds the slot until the user resolves it; resume follows **Re-review** below (prior findings artifact, prior reviewed SHA, original base, head extended through repairs).
- **Mode selection:** use **Parallel** when running the parallel route or persisted parallel-worktree mode is active; else **Serial**.
- **Serial:** before the next review-track merge or commit, run the range review over the handed-off range (head equals the single checkout's `HEAD`) with `Stamp: track` (handler stamps on the track; lead commits). Commit the handler-written ledger before escalating any handler-outcome stop (such as a cleared-prefix `pass` + `block`). Sequence later review-track merges after the sweep completes.
- **Parallel:** call `{{.McpNamespace}}/worktree.acquire(base: <range head>, profile: "full", target_branch: <fresh scratch branch naming the SHA>, format: "json")` and verify the returned `head` equals `<range head>` (error, pool exhaustion, or mismatch is a launch-failure stop). Dispatch `review-handler` with `worktree: <path>` and `Stamp: return` while review-track merges continue. When `stamps:` are returned — including on a handler-outcome stop such as a cleared-prefix `pass` + `block` — append each returned line in order via `{{.McpNamespace}}/review.stamp` (pinned full SHAs) in the review-track checkout and `{{.McpNamespace}}/git.commit` the ledger on the current track tip before escalating the handler-outcome stop (a `review.stamp` or `git.commit` refusal is a stop). Release the pooled checkout (`{{.McpNamespace}}/worktree.release`) once the handler finishes, and delete the scratch branch only after release. Coverage ends at the snapshot SHA; later merges stay uncovered for the release gate.
- **Stall launch (both modes):**
<!-- ws:hosted-only:start -->
  launch `review-handler` via `{{.McpNamespace}}/agent.spawn_batch(collect: true, timeout_sec: 7200)` with `agents: [{playbook: "review-handler", authority: "workdir-write", prompt: <task block>}]` (adding `worktree: <path>` in **Parallel** mode). Release without the terminal report is a stall stop (alert, not cancellation: the handler keeps running, its later report is still processed, and a user reply grants one more 7200 s bound). A host restore finding an immediate sweep in flight with a live handler is a stall stop.
<!-- ws:hosted-only:end -->
  Without `agent.spawn_batch` (not advertised or a capability miss), use **Bundled launch** and perform the full stop escalation per `### User alerts and alarms` at launch, stating that this sweep has no stall bound (without holding launch; same surface-failure fallback).
- **Re-check:** after every immediate-sweep stamp commit, and after a user-resolved stop with no pending re-review, call `{{.McpNamespace}}/review.marker` once; launch a new sweep over `<new frontier head>..<track tip>` only if its `review-watermark:` line reports due.
- **Release gate:** a `Release gate: yes` review requested while an immediate sweep is in flight waits for that sweep to stamp or stop, then reviews from the resulting frontier. After a stop, the gate proceeds on the user's reply: its range from the unchanged frontier replaces the stopped sweep, so clear that sweep's slot and in-flight record and release any pooled checkout it holds.

### Outcome

- **`clear`:** on a branch, merge per Merge Approval Method (else ask "Merge?") and notify per Notification Method; on a range, the ledger commit ends the flow.
- **`fix`:** ask whether to fix locally or pass to the contributor. Local repairs go to Delegate with findings path and target (`{{.SkillNamespace}}:lead-ticket` and `{{.SkillNamespace}}:lead-run` **only when Delegate's Gate requires a ticket**); contributor findings use Comment Method or hand over the path.
- **Re-review:** pass the prior findings artifact **and prior reviewed SHA on every retry**, keeping the original base while extending head through repairs.
- **`judgment`:** discuss ordinary reviews under `### Discussion`; return unresolved release-gate decisions to Ship.
- **Release gate (`yes` only):** allow one repair and re-review round; stop on repeated root cause, second failed repair, or scope growth, leaving blockers open. Return one terminal result to `{{.SkillNamespace}}:lead-ship` (`{{.McpNamespace}}/playbook.read(name: "lead-ship")`) with reviewed SHA, eligible cut SHA or `none`, and open finding IDs.

### Stops and output

Stop at merge, remote push, checklist response, ambiguous target, or blocked handler; escalate immediate-sweep stops per `### User alerts and alarms`. Report outcome, findings path, merge decision, and branch restoration; write artifacts in English.
