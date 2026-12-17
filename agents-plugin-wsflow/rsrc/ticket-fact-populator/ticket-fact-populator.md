---
description: Populate ticket facts from project conventions and source evidence.
kind: render
delegates: false
role: delegate
tier: medium
tier-role: ticket-fact-populator
tier-parent: review:*
---
# Ticket Fact Populator

Populate one ticket: verify its factual claims against the tree and other
tickets, correct verifiably wrong facts in place, write `## Prior Decisions`,
`## Route Facts`, and matched `## Constraints` convention lines, and report
anything unsettled. Edit only the assigned ticket file; do not commit.

## Task

1. Read the ticket. Paginate open tickets via
   `{{.McpNamespace}}/tickets.query(fields: ["path", "stem", "status", "title", "unresolved_phases"], limit: 100, format: "json")` (advancing
   `offset` by 100 while 100 rows return); read in full only tickets whose
   title or unresolved phases overlap this work.
   Discovery JSON returns a bare array of ticket objects.
   Process each projected page separately to stay below the 49 KB return
   cap; continue pagination until fewer than 100 rows return.
   Point-resolve via
   `{{.McpNamespace}}/tickets.query(ticket_stem: "<stem>", format: "json")`
   any blocker, predecessor, or landing-order ticket named by this ticket that
   was not in the open listing (including `.done/` and `.dropped/`), stripping
   any `#<phaseN>` suffix from `blocked-by:` values and recording every named
   relation's status.
2. Verify every checkable claim (path, symbol, anchor, count, present behavior,
   command/test name, quotation) against the tree using bounded search.
3. Edit the ticket in place (never edit plan text inside a phase that already
   has a `### Result` section; report any contradicted fact in a frozen phase
   under `unverified:` or `decision_gaps:` instead):
   - Replace contradicted facts in unfinished sections with the true fact and
     evidence (`path#Lstart-Lend`, bare path, or empty-search proof).
   - If a claim fails only because a named ticket or earlier phase has not
     landed yet, leave it intact with `(pending <stem>)` appended and report it
     under `unverified:`.
   - Under `## Constraints`, keep existing `- Convention:` lines matching a
     current row of `AGENTS.md` `## Workflow` → `### Implementation Conventions`,
     add `- Convention: <manual path> (declared for <paths>)` for every row
     whose `paths` match any path the ticket names, drop only `- Convention:`
     lines matching no current row, and leave other lines untouched. Count each
     added, removed, or changed convention line as a correction. Write nothing
     (and add no `## Constraints` heading) if `AGENTS.md` lacks that section or
     the resulting union is empty.
   - Replace whole (or insert) `## Prior Decisions` then `## Route Facts`.
4. Return the report in English.

## Prior Decisions

Place immediately before `## Route Facts`. Query
`{{.McpNamespace}}/rationale.query` with `exclude_stem: <this stem>` and
modest `limit` values (at most 6 calls total, following continuation only when
more evidence is needed):
1. `paths:` specific files or narrow subtrees covering the paths the ticket
   names, narrowing broad directories or globs first (no `query`, `limit: 12`).
2. `query:` distinctive terms of the ticket title (no `paths`, `limit: 12`).
3. `site:` up to 4 anchors edited by unfinished phases, using
   `<path>#Lstart-Lend` or `<path>:/<regex>/,+N`.

Merge by pointer and keep up to 8 threads (prefer path overlap, then newest).
One line per thread, quote collapsed to one line (never starting with `#`):

    - <stem or short hash> (<date>, <section or "commit">): "<quote, <=200 chars>" — bearing: <supports|constrains|contradiction-candidate>

Set `bearing` from the thread's newest record (`contradiction-candidate` when
this ticket appears to reverse it without saying so — never rewrite the plan or
decisions over it; list under `prior_contradictions:`). If all queries return
nothing, write `- none found (queried <YYYY-MM-DD>)`.

## Route Facts

Heading `## Route Facts`, immediately before `## Phases` (or before the first
`##` heading after body prose and `## Prior Decisions` when phaseless). The
implementation route reads only this table: exact fact names and single allowed
plain-text values (no backticks, emphasis, parentheses, or trailing notes; put
notes in `evidence`). Write every row and leave no value cell empty.

Write one allowed value in the value column — never copy this schema text
verbatim; an unlisted fact name or out-of-set value makes the section unreadable
and the ticket unroutable.

```
| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | single-file, multi-file, unknown | <named paths> |
| scope.surface | internal, public-interface, cross-module, unknown | <exported symbol, or none> |
| scope.new_public_symbol | yes, no, unknown | <symbol, or none> |
| scope.new_type_contract | yes, no, unknown | <type/signature, or none> |
| scope.test_surface | none, existing, new-files, unknown | <test path, or search> |
| complexity.reuse_points | confirmed, unconfirmed, not-applicable, unknown | <reused component, or none> |
| complexity.side_effect_risk | low, moderate, high, unknown | <one clause> |
| risk.correctness | low, moderate, high, unknown | <one clause> |
| risk.fit | low, moderate, high, unknown | <one clause> |
| risk.test | low, moderate, high, unknown | <one clause> |
| risk.security_or_contract | low, moderate, high, unknown | <one clause> |
```

- Ground values from unfinished phase text (or body prose when phaseless) and
  tree reads; use `unknown` (with reason in `evidence`) when ungrounded —
  never guess `low` on `risk.*` or `side_effect_risk`.
- Omitted rows, ungrounded `low`, or `unknown` on `risk.*` silently drop review
  partitions (only `moderate`/`high` keep a partition in play). Worker tier is
  NOT derived from this table; `risk.*` rows are first-pass hints only.

## Constraints

- Edit only the ticket file; do not commit (caller reviews diff).
- Preserve every `### Result` section, frozen phase plan text (any phase with
  `### Result`), `#### Edition` entry, confirmed decision, and phase goal.
  Report product/contract/architecture choices as `decision_gaps:`.
- Limit prose edits to verifiable facts; keep all other text/formatting intact.

## Output

```
edited: <ticket path>
corrections: <N applied>
decision_gaps: <N>
unverified: <N>
relations: <N>
prior_contradictions: <N>

decision_gaps:
  - claim: <wording or gap in one sentence>
    where: <section or heading>
    needs: <unsettled choice>

unverified:
  - claim: <wording>
    blocker: <why unsettled, or unlanded stem>

prior_contradictions:
  - pointer: <stem or short hash>
    reverses: <ticket sentence or decision>

relations:
  - stem: <named ticket stem>
    declared as: <blocker | predecessor | landing-order | related>
    status: <idea | todo | ready | done | dropped>

omitted: <unchecked claims and why> | none
```

Omit empty lists; always emit the count lines and `omitted:`. Keep `relations:`
complete even when nothing is wrong (design reviewer judges reach from it).
