---
title: "Expose the Pi reviewer spawn write-scope requirement before dispatch"
related:
  - 260927-bug-code-reviewer-spawn-requires-undocumented-write-scope
  - 261115-bug-pi-reviewer-write-scope-discoverability
  - 261114-bug-ws-pi-reviewer-spawn-hidden-write-scope-contract
  - 261004-research-pi-reviewer-report-scope-discovery
---

# Expose the Pi reviewer spawn write-scope requirement before dispatch

## Background

During 777 integrated-harness review dogfooding on 2026-11-15, a root-rendered `reviewer` prompt was passed to `ws-agent-spawn` with a model, alias, working directory and review task. The tool schema described `write_scopes` as optional. Dispatch refused before allocation with `ws-pi-agent: code reviewer requires exactly one file write scope`.

The root then allocated one report path through `ws/path.generate` and retried with exactly that file grant; dispatch succeeded with one bound scope. The report-only restriction is useful. The surprise is that callers discover its mandatory shape only after a refused call, although the advertised generic spawn contract makes the field optional and the review procedure tells callers that reviewers allocate report artifacts themselves.

## Evidence

- Refused dispatch: `ws-pi-agent: code reviewer requires exactly one file write scope`.
- Successful retry: reviewer alias `effects777-integrated-review`, agent `cb6b0287-525d-499f-a6f4-9b6488707d19`, response `write_scopes: {status: bound, count: 1}`.
- The first request allocated no agent; the retry used the same rendered prompt and one lead-allocated report path. No permission guard was bypassed.
- This is observed tool-contract friction, not evidence of a review defect or failed browser acceptance.

## Consolidated evidence (2026-11-15)

The related captures all concern the same reviewer-specific exact-file grant
being absent from the advertised dispatch path. This recent bug is the survivor
because it includes a successful retry identity and the allocation-ownership
mismatch; the research capture does not represent a separate repair contract.

- `260927-bug-code-reviewer-spawn-requires-undocumented-write-scope`: a
  release-range sweep rendered correctness, fit and test partitions without
  supplying/requesting artifact paths. All three spawns failed with
  `code reviewer requires exactly one file write scope`. The lead inferred
  `ws/path.generate(kind: "review")`, an output-path instruction and the sole
  exact-file grant. Whether allocation belongs in rendering or explicitly in
  `lead-review` was left unsettled.
- `261004-research-pi-reviewer-report-scope-discovery`: the 2026-10-04 release
  gate rendered `code-review-correctness` with tier `large`, model `gpt-6.1-sol`
  and effort `high`; the response neither allocated nor stated a report grant.
  Spawn without `write_scopes` returned the same exact refusal recorded above.
  The lead subsequently allocated review paths for retry, but that capture
  explicitly did not record a successful retry. It confirmed no decisions and
  selected no proposal. Its open question remains where discovery belongs:
  rendered metadata, adapter contract or a generic reviewer hook.
- `261114-bug-ws-pi-reviewer-spawn-hidden-write-scope-contract`: sweep (794)
  refused all three correctness/fit/test partitions before returning agent IDs.
  One generated report path and exact-file grant per reviewer allowed all three
  dispatches. That capture prefers surfacing/documenting the requirement over
  weakening isolation. Its candidate T0 classification applies only if the
  correction merely clarifies guidance; it is not a settled tier for a future
  implementation. Its verification boundary excludes building/swapping the
  shared daemon, and successful retry is not implementation acceptance.
- `261115-bug-pi-reviewer-write-scope-discoverability`: the D-C2/UI-T5 static
  review on 2026-11-14 failed for rendered `code-review-lite` despite an
  explicitly named report destination. The Pi lead routing guide also omitted
  the condition. Reissuing with one exact-file scope succeeded as reviewer
  `edbd2da2-560d-4373-a078-93a83a503cf7`. No source mutation or tests occurred.

These are historical observations, not a fresh audit of current guidance. Any
shipped-text change still requires applicable authoring/boundary manuals and
approval; capture grants no new review gate or runtime action. Preserve read-only
source access and generic non-reviewer behavior. No allocation mechanism or
protocol change is selected by this consolidation.

## Constraints

- Preserve the report-only reviewer write boundary. Do not relax it merely to make the original request succeed.
- Ticket capture authorizes no implementation, schema change, or change to reviewer permissions.
- Before implementation, inspect the actual adapter guard, rendered reviewer instructions, spawn schema and lead review procedure. Choose the smallest consistent contract and classify any exposed cross-version change.

## Phases

### Phase 1: Align reviewer dispatch guidance with the enforced scope contract

Make the enforced reviewer report grant discoverable before dispatch and reconcile who allocates the report path. Add focused coverage for missing, multiple and exactly-one report grants, plus the documented lead-to-reviewer handoff. Preserve generic non-reviewer spawn behavior. Settle the concrete surface after investigation rather than assuming that every spawn must require a scope.
