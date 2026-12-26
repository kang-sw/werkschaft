---
summary: Authoring standard for skills, playbooks, agent prompts, conventions - rules, layouts, audits
---

# Skill Authoring

Standard for every shipped skill, playbook, agent prompt, convention; read
before editing any. Target: **fewest lead turns and stops per ticket at
unchanged review quality.** Scarce: user attention per stop, latency, worker
context — not lead context.

## Reader Model

- Reader reads everything, treats every imperative as binding, needs no
  repetition. Failure mode: over-compliance — applying a rule beyond its scope,
  taking the heavier path when unsure.
- So every rule states when it applies and its default otherwise. A one-clause
  rationale is content: it decides non-application.
- Tiers: **Worker** (risk-selected render tier, whole ticket): outcome,
  constraints, closed stop list. **Cheap-tier delegate** (fact population,
  survey, review scouting): bounded task, pointer inputs, fixed output shape.
  Text written for one tier is wrong for the other.

## Layer Model

Each sentence belongs to exactly one layer. Layers 1–2 are MCP-owned: delete
their content from prose unconditionally.

| Layer | Owns | Model-accessible? |
|-------|------|------|
| 1 — MCP schema | Field names, types, enums, call format, response fields | Yes (tool discovery, response) |
| 2 — MCP internal | Deterministic computation and all post-call output text (`Next:`, todo instructions) | No; arrives in the response |
| 3 — Prose | Pre-call only: what to observe, judgment the tool cannot compute, non-obvious edge cases, the stop list | Yes |

Test every section (burden on keeping): same outcome from Layer 3 + tool
schemas alone → delete; says what to do with post-call tool output → delete,
after confirming against the tool's actual output text; uncertain → delete (a
missing Layer 3 line costs one wrong execution; a stale Layer 1/2 copy drifts
silently).

Exempt: text rendered verbatim into a delegate prompt (`playbook.render`
payloads, template blocks): its reader has no session context, so apply the
layouts below to it, not this test.

Tests for a prompt change assert structure, mode branching, or tool contracts,
never wording: see
[`testing.md`](testing.md#no-verbatim-prose-pin-tests).

Move logic into a tool only when deterministic (git range, directory move,
stamp). Never move judgment into a model-prepopulated tool input: that adds a
fact-gathering turn and grows routing surfaces.

## Rule Lifecycle

- A rule cites, in one clause, a failure observed on the current worker tier;
  no citable failure → delete. On tier change, reproduce each rule's failure or
  delete the rule.
- Repeated friction does not justify a gate. A gate defaulting to the heavier
  path is a defect: state the cheap default and the escalation condition.
- Unspecified cases are intentional judgment gaps; leave them empty.
- Compress before adding: delete filler and duplicates; keep exact technical
  nouns, and full grammar where compression could change order, ownership, or
  safety.

## Rule Tests

Every rule passes all seven: **Falsifiable** (a concrete violation can be described) · **Actionable** · **Scoped**
(non-application or cheap default stated) · **Non-derivable** (not inferable
from code, tests, tool schemas) · **Failure-cited** (reproducible on the
current tier) · **Non-redundant** (no other line covers it) · **Resolvable downstream** (resolves with
only what bootstrap installs; see `ai-docs/manuals/shipped-surface-boundary.md`
for what shipped text may not name).

Grouped rules allowed: `Group Name` / `- <rule>`. Group names classify; they
are not rules.

## Style

- State outcome, constraints, stop conditions. Steps only where order is a
  safety property.
- Prohibitions stay prohibitions; preferences state their default.
- At most one example, only of an output shape.
- No doctrine sections: the optimization target is the file's first sentence;
  rationale sits on the rule it justifies (doctrine paragraphs served readers
  that re-derive dropped rules; this reader keeps them).
- Pointers: inputs are paths, stems, ranges; another agent's summary is never
  sole input; structured output carries an explicit omitted/deferred field.
- Shared text names MCP tools `{{.McpNamespace}}/tool.name`; skills reference
  other skills only as invocation targets `{{.SkillNamespace}}:<skill>` (name
  target and entry, never its internal judgments; handoffs share the conversation, so no carry block). Name
  only runtime primitives; state a planned surface as a required MCP contract.
  Show an optional argument only for its non-default value; omit `root` for the
  current repository.
- Large literal payloads: `prompt: <block below>` / `question: <block below>`.
  Common primitive guidance lives in the workflow manual; skills name the
  primitive and only its local non-default arguments.
- Shared text: `user` = the human; worker escalation names `the lead`.
  Delegated prompts in English.
- User-approval gates: direct user invocation only; chained invocations re-ask
  only for the Approval Protocol's always-ask category.

## Layouts

Directives at the top.

- **Lead skill** (thin): coverage → lead's role here (converse, manage ticket
  inventory, spawn, first-line escalation) → user-facing stops → Output. No
  worker procedure.
- **Worker playbook** (`kind: render`): Identity/addressee (lead-capability
  key, reports to the lead, never waits for a human) → pointer Inputs (ticket
  path and stem, declared conventions hook, cited manuals) → Constraints →
  closed stop list → Report shape. Self-contained through pointers; the caller injects
  communication rules, never written into the playbook.
- **Cheap-tier delegate**: Identity → one bounded task → pointer inputs → fixed
  output shape with an omitted/deferred field. No judgment beyond the task.

## Audits

**Fresh-reader audit** — once per skill or playbook before it lands, not per
edit.
1. A separate reviewer reads only the target file (no conversation, docs,
   metadata); bar: a good-faith reader applying the stated purpose without
   hunting for loopholes.
2. Flags: awkward, surprising, context-dependent, underspecified,
   contradictory, duplicated, orphaned, missing end-state wording, Layer 1/2
   restatement, **a rule sending a careful reader down the heavier path when
   unsure**, **a rule preventing a failure the current tier does not commit**,
   over-negation (several exclusions where one positive owner/default would
   do), defensive disclaimers changing no action or stop, rationale repeating
   a rule instead of narrowing scope.
3. Per finding: quote, issue, severity, suggested rewrite or deletion.
4. Classify `fix` · `risk accepted` (record cost) · `intentional difference` ·
   `out of scope`. Edit `fix` only. One cycle; a second only if a fix produced
   a new finding.

**Package checks** — before changing canonical wsflow skills, resources, or
hooks, read `ai-docs/manuals/wsflow-mirroring.md` (curated contracts, generated
artifacts). Edit canonical sources directly.

The routing-coverage audit is retired with its routing surface; a resolver's
verdict set is covered by that tool's tests.
