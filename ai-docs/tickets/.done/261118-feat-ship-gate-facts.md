---
title: "lead-ship release gate의 기계적 판정을 Go로 옮기고 follow-up 재확인을 ship-handler로 넘기기"
related:
  261117-refactor-playbook-compression: prerequisite - its lead-ship split (9ce62f010) is the text this ticket shortens
  261214-feat-review-workflow-two-cursor-and-cleanup: context - landed the 2-cursor review.marker (found, open_claims, pending_fix_heads) these facts extend
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: b6206fc461b1ba9d
sage-review-design-reviewed: b6206fc461b1ba9d
promoted: 2026-12-26
completed: 2026-12-27
---

# Move the release gate's mechanical checks out of lead-ship prose

## Background

`lead-ship` is 1233 words, 491 of them the `## Release gate` section (counted
2026-12-26 with `wc -w`; the gate runs from `## Release gate` to `## Execute`).
The owner observed (2026-11-18) that much of the gate is mechanical procedure.

The gate's six steps split as follows:

- Mechanical: step 1 (query review follow-ups, re-check each against `HEAD`,
  resolve fixed ones through `resolves`), step 2 (read `review.marker`'s
  `found`, `open_claims`, and `pending_fix_heads` first), step 4's
  unreviewed-commit count, and step 4/5's eligible cut (the folded frontier
  head after the gate's review, eligible only when it is a clearing
  `pass`/`concern` frontier and `pending_fix_heads` is empty).
- User judgment or lead-only: step 3's bootstrap / review / neither choice,
  step 4's `lead-review` run (a lead skill that asks the user on `fix` or
  `judgment`, and that a worker cannot start), step 4's release-disposition
  question on an existing `concern`, waiting for or resolving open claims, and
  every override.

The gate's prose rules each came from an incident in which a model misread one
of the mechanical steps: an empty ledger read as "0 unreviewed commits" shipped
all history unreviewed (f3ac6a20d), and a `bootstrap` seed was counted as
clearing a cut point (b517cdffc). That is why the mechanical part moves into
code rather than into a smaller-tier worker's prose.

## Decisions

- **Split shape.** Go computes the gate's mechanical facts (marker found,
  frontier head, the unreviewed range and its commit count, and the cut point
  a completed review clears) and returns them to the lead; `ship-handler`
  takes step 1's follow-up re-check; the lead keeps step 3's choice, step 4's
  `lead-review`, and every override. The track landed first and this runs as
  its own unit. (139)=a. Rejected: implementing it on track/playbook before
  landing (delays a tested unit); moving the whole gate text into
  `ship-handler` at tier medium without Go (hands the misread-prone steps to a
  weaker reader); waiting for the epic's ship child `ship-runner` (blocked on
  foundation Phase 2).
- **Live surfaces only.** The former parent `261116-epic-lead-orchestration-profile`
  was dropped (2026-12-26), so the ticket carries no `parent:`; the untracked Pi
  mirror wording is removed and only tracked `agents-plugin-wsflow/` skill and
  playbook resources are targeted. (7687)=a.
- **Surface: extend `review.marker`.** The facts are T0 additive optional
  input/output on the existing `review.marker` tool; old callers see the legacy
  shape byte-for-byte. (7688)=a. Rejected: a new standalone MCP tool (a second
  read of the same folded ledger state, more catalog surface); backlog/drop
  (leaves the misread-prone steps in prose).
- **Fact fields.** `review.marker` gains an optional `candidate` argument (a
  revision, resolved to a full SHA). When it is passed, `format: json` adds
  `candidate` (resolved SHA), `unreviewed_count` (always present with
  `candidate`, including `0`; with `found: false` it counts all history
  reachable from the candidate, never `0` from an empty base), and
  `eligible_cut` (the frontier head, only when `found` is true, the frontier
  verdict is `pass` or `concern` rather than a `bootstrap` seed,
  `pending_fix_heads` is empty, and the frontier head is an ancestor of or
  equal to the candidate; otherwise omitted). The unreviewed range is
  `<head>..<candidate>` when found (commits reachable from the candidate but
  not from the frontier head, which stays well-defined when the head is not an
  ancestor of the candidate) and all of `<candidate>` otherwise; it is not a
  separate field. An unresolvable `candidate` returns a visible error, never
  the legacy shape without the fact fields. `eligible_cut` is an upper bound:
  the gate prose says the lead may still narrow it after step 4's
  release-disposition question on an existing `concern`, because commits with
  unresolved findings stay ineligible. Text mode appends one `gate facts:` line with the same
  three values. Without `candidate` both modes are unchanged. (8780)
  technical: flat additive `omitempty` fields over a nested `gate` object -
  matches the existing flat 2-cursor fields and keeps one JSON level for
  prose to branch on.
- **No-review cut reporting.** When no clearing review covers the frontier
  (empty ledger, bootstrap seed, pending fix witnesses), `eligible_cut` is
  omitted and the gate prose reads that as `Cut point: none` unless the lead
  takes an explicit override; an override (including step 3's bootstrap) keeps
  pinning the review-track tip at override time in prose, never through a
  fact. (8781) technical: omission over a sentinel value - the gate already
  maps absence to `none`, and a sentinel SHA could be misread as a cut.
- **Follow-up re-check in `ship-handler`.** The lead passes
  `Follow-ups: <start>..<end> | all | none` in the task block. `<end>` is the
  pinned `Cut point:` (after any narrowing of `eligible_cut`) when there is
  one, otherwise the candidate SHA (the pinned review-track tip on an
  override); the `<start>` rule is unchanged
  (no later than just before the previous release's own gate, else `all`);
  `none` when the gate does not run (`release-boundary` absent), matching
  today's flow, and the handler then runs no re-check. The handler runs
  `git.followups(category: "review", min_level: "minor", range: ...)`,
  re-checks each `important`/`critical` item against the release head, puts
  fixed or target-gone ids in `resolves` on its first release commit (a
  `chore(review)` commit when the release would make none), lists `minor`
  items, and reports the result to the lead for the user; it never blocks.
  Ending the range at the cut (else the candidate) keeps follow-ups accepted
  by this gate's own `lead-review`, and follow-ups recorded above an earlier
  cut whose code the release head lacks, for the next gate (d7ce74dd6), and the resolving
  commit is post-cut, so the lead's existing post-cut delta review covers it.
  The lead-supplied `Resolves:` input is replaced by this re-check. (8782)
  technical: cut-bounded range over `..HEAD` - an unbounded range would
  surface this gate's own accepted findings in the same release, and a range
  past an earlier cut would let the handler mark findings "target gone"
  against a release head that never contained their code and close them on
  Merge back.

## Constraints

- The gate's behavior is preserved: found-first, `open_claims` are waited for
  or resolved before the gate's review, only a `pass`/`concern` frontier with
  empty `pending_fix_heads` is an eligible cut, the gate itself calls no
  `review.stamp`, the marker moves only through bootstrap and `lead-review`.
- `review.marker` stays read-only unless `bootstrap: true`; computing the facts
  adds no ledger write and fails closed on a fold error like the current JSON
  path.
- Compatibility is T0 (`ai-docs/manuals/release-compatibility.md`): additive
  optional argument and `omitempty` output fields; shipped playbook text and the
  binary embedding it move together, so the new prose never calls an older
  binary without `candidate`.
- The facts name no workflow profile or role, so a later ship runner can reuse
  them.
- Playbook prose is drafted by the lead with the owner (carried from the
  dropped epic's (09)): the implementer lands prose the lead supplies, or,
  when none is supplied, drafts the `lead-ship` and `ship-handler` changes and
  stops for the lead's review before committing them. (8783) technical:
  draft-then-stop over implementer-final prose - keeps the constraint while
  Phase 1 stays executable.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

## Prior Decisions

- 78f9f0bd6 (2026-12-14, commit): "Only immediate sweeps stamp claimed; ordinary and release-gate reviews stamp clearing verdicts only, and lead-ship waits for or resolves open_claims before its gate review." — bearing: constrains
- 78f9f0bd6 (2026-12-14, commit): "docs(wsflow): 2-cursor claimed/pass immediate sweeps, targeted repair re-review, retire cleared-prefix bisection" — bearing: contradiction-candidate
- fd2a81853 (2026-12-14, commit): "feat(mcp): 2-cursor review.marker, claimed-cursor merge handoff, folded release evidence" — bearing: supports
- 261214-chore-mcp-schema-diet-tickets-review-agents (2026-12-16, Result): "T0 in both directions. Valid calls keep the same arguments and handler output." — bearing: supports
- 9ce62f010 (2026-11-18, commit): "docs(lead-ship): split into lead-ship, ship-handler worker, and ship-config" — bearing: supports
- b517cdffc (2026-11-10, commit): "fix(lead-ship,ship/ws): close cut-point gate bypass; lead-only steps, conflict-safe merges, one stop rule" — bearing: constrains
- 96fe1e6b9 (2026-11-10, commit): "Release gate step 5 (new) covers steps 3 and 4: a bootstrap or explicit-base review also ends with a re-read marker head as cut point." — bearing: constrains
- d7ce74dd6 (2026-10-02, commit): "The follow-up query is the gate's first step, ahead of review.marker, so follow-ups that this gate's own lead-review accepts are first shown at the next gate" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/server_git.go; agents-plugin-tool/internal/mcp/server_dispatch_tickets_playbook.go; agents-plugin-tool/internal/mcp/toolsot/11_tickets_review_path.d.ts; agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md; agents-plugin-wsflow/rsrc/ship-handler/ship-handler.md; generated tools_generated.go, testdata/tools_golden.json, rsrc/manifest.json |
| scope.surface | public-interface | review.marker MCP argument and JSON return shape plus shipped lead-ship and ship-handler playbooks |
| scope.new_public_symbol | no | extends existing review.marker with optional candidate argument; no new tool |
| scope.new_type_contract | yes | reviewMarkerJSON gains candidate, unreviewed_count, eligible_cut |
| scope.test_surface | new-files | new gate-facts test beside review_watermark_checkpoint_test.go TestServeStdioReviewMarkerFormatJSONReturnsStructuredFrontier |
| complexity.reuse_points | confirmed | readReviewLedgerState and reviewMarkerJSONValue in server_git.go; wsreview.LedgerState in internal/wsreview/ledger_state.go; wsreview.VerdictBootstrap in ledger.go |
| complexity.side_effect_risk | moderate | rewrites the shipped release gate and ship-handler inputs used by every gated release; marker stays read-only |
| risk.correctness | high | a misread unreviewed count or cut point ships unreviewed history per f3ac6a20d and b517cdffc |
| risk.fit | moderate | must preserve 2-cursor open_claims and pending_fix_heads semantics from 261214-feat-review-workflow-two-cursor-and-cleanup |
| risk.test | moderate | ledger fixtures needed for empty, bootstrap, block-above-prefix, zero-commit, pending-fix and open-claim cases |
| risk.security_or_contract | moderate | T0 additive MCP surface must keep legacy byte-identical JSON without candidate |

## Phases

### Phase 1: Gate facts in Go, gate prose on top of them

Add the `candidate` argument and the three fact fields to `review.marker`
(`toolsot/11_tickets_review_path.d.ts`, `reviewMarkerJSON` and
`handleReviewMarker`), with tests covering an empty ledger (count is all
history, no cut), a bootstrap seed (no cut), a trailing block above a cleared
prefix (cut stays at the prefix head), a zero-commit frontier (count `0`, cut
present), a pending fix witness (no cut), open claims (facts still reported), a
frontier head that is not an ancestor of the candidate (no cut, count of
`<head>..<candidate>`), an unresolvable candidate (visible error, next to the
fold-error case), and the no-`candidate` call keeping the legacy JSON. Rewrite `lead-ship`'s
release gate to branch on the returned facts, and move the follow-up re-check
into `ship-handler` per **Follow-up re-check in `ship-handler`**; regenerate
the tool catalog and the resource manifest.

Verification: from `agents-plugin-tool/`, `go generate ./internal/mcp`,
`WS_REGEN_TOOLS_GOLDEN=1 go test ./internal/mcp -count=1 -run '^TestToolsGoldenParity$'`,
then the new gate-facts tests, `^TestServeStdioReviewMarker` and
`^(TestToolsGoldenParity|TestPlaybookRender)` targeted `internal/mcp` runs, and
`go test ./internal/wsrsrc -count=1` pass; from the repo root,
`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`,
`python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, and
`python3 -m unittest discover agents-plugin-wsflow/tests` pass; `lead-ship`'s
total and `## Release gate` word counts are recorded before (1233 / 491) and
after; the counts are evidence only, not a pass/fail ceiling (8784)
technical: measured-not-gated over a new word budget - the budget came from
the dropped epic and correctness of the gate outranks length.

### Result (8f51b4c844) - 2026-12-26

Landed on `impl/develop/baton-broom-sedan` over `bd8fd2dc3e..8f51b4c844`:

- `d246ba1f18` spine: optional `candidate` argument on `review.marker` (toolsot
  `11_tickets_review_path.d.ts`, regenerated `tools_generated.go`,
  `tools_golden.json`, return-shape baseline). Flat additive omitempty JSON
  fields `candidate`, `unreviewed_count`, `eligible_cut` (8780). The d.ts delta
  is the argument plus one `@returnsGo` doc sentence; the brief is unchanged
  and `@catalogReturn` stays auto.
- `0c02b824f4` handler: candidate resolution before any bootstrap write,
  gate-fact computation (`server_git.go`), `wsreview.CountCommitsLocal` +
  `TestCountCommitsLocal`, and 11 `TestServeStdioReviewMarkerGateFacts*`
  behavior tests. `eligible_cut` is absent when a pending fix witness exists
  (`TestServeStdioReviewMarkerGateFactsPendingFixWitnessNoCut`; the AI Context
  of `9f9dd3c290` misnames it `...HasNoCut`). It is also absent with no pass
  frontier (8781) and with a non-ancestor frontier. Open claims do not
  suppress facts. The "cut only when `pending_fix_heads` is empty" rule moved
  from the three retired Python phrase pins to this Go test.
- `9f9dd3c290` prose: `lead-ship` release gate branches on the returned facts;
  `ship-handler` gains the `Follow-ups:` input and the cut-bounded follow-up
  re-check (8782); manifest regen; release-compatibility row 107 (T0
  additive), "Next new row" corrected to 108.
- `8f51b4c844` review repair: the follow-up re-check is a standalone rule
  (after Cut, before the first release commit, whatever order the ship config
  states). A present non-string `candidate` is a visible error before any
  bootstrap write.

Decisions: (8326)=a, budget: brief unchanged, generated files in their own
commit, landing waits on ws-curl Phase 2's brief compression plus regenerate
so `TestToolCatalogTiersAndBudget` passes (no cap bump). (8327), refinement
of (8782): the `Follow-ups:` form is `<start>..<end> | <end> | none`, because
literal `all` cannot carry the cut end.

Word counts (8784, evidence only): `lead-ship` total 1233 -> 1123;
`## Release gate` 491 -> 316.

Verification (at 8f51b4c844): `go vet ./internal/mcp` ok;
`go test ./internal/mcp -run '^(TestServeStdioReviewMarker.*|TestPlaybook.*|TestToolsGoldenParity)$'`
ok; `go test ./internal/wsrsrc` ok; `go test ./internal/wsreview` ok (at
0c02b824f4, unchanged since); `generate-package-assets.py --check` 0;
`python3 -m unittest discover agents-plugin-wsflow/tests` 271 tests, 1
failure, `test_go_string_literals_downstream_neutral` on
`agents-plugin-tool/scripts/grammarpack/runtime.go` (file unchanged vs
`bd8fd2dc3e`). Open: `TestToolCatalogTiersAndBudget` full-lead 32072 B vs
32000 cap, pending ws-curl Phase 2 per (8326).

Review: FULL, four lenses at large over `bd8fd2dc3e..9f9dd3c290`
(performance, fit, test clean with minors; correctness 1 Important, fixed in
`8f51b4c844`). Round 2 correctness:large over `9f9dd3c290..8f51b4c844` clean.
No escalation signal. Deferred minors: no lead-ship recovery route for a
diverged or non-ancestor frontier (Go fails closed: no cut); no extra
handler-level fail-path tests; `commitsAheadFromBase`/`CountCommitsLocal`
consolidation.

#### Edition (8802aaff18) - 2026-12-27

Integrated develop `86d74e5a4d` (ws-curl Phase 2, code.symbols) as merge
`9a641bd7d1`; generated files were regenerated, not hand-merged.

- Release-compatibility: the `review.marker` row is 109, not 107 as stated
  above (develop's 107, 108 and 110 are unchanged). Next new row number is 111.
- Budget, open above, is closed: `TestToolCatalogTiersAndBudget` passes with no
  brief changed (standard lead 23710/24000, full lead 31840/32000).
- `8802aaff18`: the full `internal/mcp` run found the `review.marker` schema at
  1467 B against the 1450 B per-tool cap, a miss in the earlier targeted runs.
  The `candidate` sentence in the description is shorter; its meaning is
  unchanged.
- Verification: full `internal/mcp` and `internal/wsreview` on Linux at
  `9a641bd7d1`; at `8802aaff18`, the schema-cap, catalog, golden, return-shape
  and review.marker tests, `internal/wsrsrc` and the package-assets check pass.
  One `internal/mcp` failure remains,
  `TestCompactDescriptorHasNoAgendaPreSave`: the `compact` brief lacks
  "compaction"; brief and test are both unchanged from develop `86d74e5a4d`.
- Review: correctness:large and fit:large over the merge delta, and
  correctness:large over `9a641bd7d1..8802aaff18`, all clean.
