## Review ({{.SkillNamespace}}:lead-review)

review-handler owns reviewers/ledger; lead target/decisions.

### Target

- Range base..head wins; no checkout, config optional.
- Branch/default: ai-docs/_review.local.md (absent → `{{.McpNamespace}}/playbook.read(name: "review-config")`); record branch,
  fetch/checkout per Remote, offer restore; range merge-base..head.
- git.diff stat on target/range: configured blocked paths → report/stop, offer removal/abandonment. Config checklist → user together.
- Release gate yes **only** when invoked by Ship's gate; otherwise no.

### Review

**Bundled launch** `review-handler`, authority: "workdir-write", child-spawn capable. Higher tier unavailable → perform rendered handler,
asks to user.
Task:
```text
Scenario: branch | range. Range: <base>..<head>. Config: <path> | none.
Authority: <ticket or inline contract> | none. Block ticket: <stem> | none.
Release gate: yes | no. Accepted dispositions: <finding ID/disposition> | none.
Retry: <prior findings artifact and prior reviewed SHA> | none.
```
Relay findings/outcome in user's language; ask-user → user then same handler.
Range → git.commit ledger: followups review/path:line summary/level; unfixed accepted Important=important. git.followups at ship; gate
concern IDs/dispositions in AI Context.

### Outcome

- clear: branch → config Merge Approval Method else ask “Merge?”, then Notification Method; range → ledger commit terminal.
- fix: ask local/contributor. Local → Delegate findings path/reviewed target, bounded repair; **only Gate** requires Ticket/Run. Contributor
  → Comment Method else path.
- Re-review: prior artifact **and prior reviewed SHA every retry**; original base, head through repairs.
- judgment: ordinary → Discussion; release gate → unresolved decision to Ship.
- **Release gate yes only:** one repair/re-review; repeated cause, second failed repair, scope growth → stop; blockers stay open. Return one
  terminal result to {{.SkillNamespace}}:lead-ship: reviewed SHA, eligible cut SHA/none, open finding IDs.

### Stops and output

Stop at merge, remote push/modification, checklist response; ambiguous target/blocked handler → resolve first.
Outcome/findings path/merge decision/branch restored or declined; artifacts English.
