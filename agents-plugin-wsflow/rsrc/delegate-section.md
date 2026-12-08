## Delegate ({{.SkillNamespace}}:lead-delegate)

Bounded task to executor, including follow-ups.

### Gate

- Recheck on scope change: settled outcome, nameable files → delegate.
- Open decisions/new type/export/module/contract, phases/outliving session/unnameable scope → Ticket then Run.
- Existing ticket → Run; trivial todo/ready 1–2 files, no design/compatibility risk/open decision/new structure → propose Delegate; user yes
  permits close citing commit.
- Review repair uses this gate. Review need alone requires no ticket: review-track sweep covers commits, otherwise offer Review.

### Assignment

Give outcome, paths, authorized actions, settled constraints, verification, return boundary; size by Choosing a tier.
- Source/tests/mechanical docs/config → `{{.McpNamespace}}/playbook.render(name: "delegate-implementer:<size>", context: {plan_stem: <short
  kebab-case>})` with lead session_key.
- UI/visual/interactive dominant leaf → delegate-implementer:design:<size>; logic/backend/data default.
- Other checkout: root_override + same spawn worktree; explicit-render path, returned prompt/tier (model/effort if host needs them), **authority:
  "workdir-write"**.
- Write render's **plan-path before spawn**, immutable afterwards; instructions via messages. No executor commits it → delete.
- Commands/builds/tests/linters/assets/restarts/Git inspection → **Bundled launch** ops-runner[:<size>], authority: "workdir-write";
  commit/non-force push only if assigned. Flow-owned git.* stays lead-owned.
- Reader prose → **Bundled launch** prose-writer[:<size>], authority: "workdir-write"; mixed: code then prose.
- Investigation → **Bundled launch** explore[:<size>], authority: "read-only", sources/gaps required.
- Other tasks → **Bundled launch** delegate-report:<size>, explicit assignment authority.

### Continuity and return

Follow-up: same executor via `{{.McpNamespace}}/mailbox.send`; new assignment/judgment: fresh.
Preserve label/handle/purpose/state/result/next instruction; lost handle → explicit replacement.
delegate-report: done → check assignment, corrections same agent; blocked/ask-user → relay tell_user/ask, answer same agent.
Broader scope → ticket carrying brief; never widen assignment.
