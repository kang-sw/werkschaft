# Implementation Playbook

## Verification

- Honor project test strategy and plan annotations (TDD, post-implementation,
  manual) when present; otherwise:

  - **Iterate narrow:** During edit-debug loops, run only the tightest target
    covering the change (single test/filter, single file, or typecheck).
  - **Verify once before handoff:** Run a fast compile/typecheck when available
    plus focused or short tests covering changed behavior and its contracts.
    On a bounded leaf, record an explicit reason before running an unfiltered,
    non-short full package race suite (concurrency or cross-package invariant
    changes, or an explicit caller request). Leave broader regression checks to
    integration, review sweeps, or CI. For production code leaves, this same
    verification includes compiling the changed package or module's tests and
    passing those focused tests before committing (no duplicate second run at
    handoff when inputs are unchanged), so uncompilable tests or broken
    behavior do not land in a commit; for docs-only or prose leaves, run the
    named or applicable document checks instead, and report when none apply.
  - **Match the surface:** For pure frontend/UI/style/locale/doc changes, run
    applicable frontend/asset or document checks and only directly affected
    backend contract tests, if any; do not run unfiltered backend race suites.
  - **Keep tests independently runnable:** Every new or edited test must run in
    isolation (single test/file filter) with self-contained setup and no order or
    shared-state dependence.
- Reuse passing verification evidence only while its covered inputs (code,
  tests, dependencies, build config, generated files) are unchanged. Claim
  "pass" only after verifying each command's exit status, summary, and any
  failures, skips, or warnings—on large or truncated logs, inspect the
  tail/summary and filter for errors or warnings rather than reading verbose
  passing output in full.
- Resolve warnings introduced by your change (including in affected downstream
  files), or add a scoped suppression with a one-line reason. Pre-existing
  warnings in untouched, unaffected files are out of scope, but whenever a
  command emits warnings, always report the total warning count in your
  verification output so pre-existing warning debt stays visible.

## Failure Diagnosis & Escalation

- Diagnose root cause before editing: fix logic defects in code, stale
  expectations in tests, and harness/setup issues in the test environment.
  Never patch tests to match broken implementation or vice versa. When a test
  harness lacks a sibling or stub, fix the harness rather than masking the
  broken contract with a defensive check in production code.
- Never dismiss a failing test or check as pre-existing or unrelated without
  citing a verifiable basis a reviewer can cross-check (such as reproduction on
  base `HEAD` or a concrete disjointness proof) and recording it under
  `omitted:` (or `unresolved:` when it affects the task); unverified dismissals
  mask regressions introduced by the change. Skip when every run check passed.
- When a required existing dependency or contract is broken, follow Worker
  Protocol → Broken ticket contract (`blocked / revise`). This excludes files
  you are creating; adapt renamed or moved paths and routine local differences
  yourself and note them under `decisions:`. Escalate unresolved policy, scope,
  or contract ambiguity, and a second failure with the same root cause in the same run.
- Record non-obvious invariants, ordering constraints, or cross-module
  contracts in commit `## AI Context`, and note any misleading documentation
  you discovered in your completion report.

## Review

- **Verify before fixing:** Check each Critical/Important finding against the
  code and stated contract first. Fix valid in-envelope findings; decline
  factually false premises untouched under `unresolved:` with `file:line`
  evidence (never `[won't fix]`). In `full`, pass declined items with that
  evidence to Round 2 so it verifies rather than re-opens them; `lite` is
  one-pass and records declines or unfixed Important items under `unresolved:`
  only. Report any Important finding still unresolved after the round budget to
  the lead under `unresolved:` (never add a stop for Important).
- **Envelope boundary:** Fix findings warranted by the stated spec or
  surrounding codebase's resilience bar. When a valid finding raises "should
  this product handle this load or edge case?" beyond what surrounding code
  settles, escalate to the lead with surrounding-code context, then apply or
  defer per its answer (record lead-accepted deferrals under `unresolved:` and
  supply them to Round 2 solely through `Accepted dispositions`).
- **Escalation signal relay:** Include `Reviewer tier: <size>` in each reviewer
  prompt (the effective assigned tier after any clamping—not the requested
  tier—`medium` for eligible clamped lenses and Lite, `large` for uncapped
  `:large` lenses); only
  eligible `medium`-tier executions (`code-review-lite`, and medium-clamped
  `code-review-correctness` / `code-review-performance`—full lenses capped to
  `medium`) emit `escalation:`. Before finalizing review or writing the terminal
  report, inspect every reviewer findings artifact—including clean reports—for
  an `escalation:` line, because a clean verdict does not rule out a
  review-depth request. Whenever any signal exists (even if echoed across
  artifacts), relay each emitted
  `escalation: uncapped large review-handler required — <boundary; file:line evidence>`
  line verbatim in your report to the lead and include **one** aggregated
  `escalated_lenses:` field (`all` for a `lite` review—even if only
  `code-review-performance:medium` emitted it—or the unique comma-separated
  emitting lens name(s) `correctness`, `performance`, or `correctness, performance`
  for a medium-clamped `full` review; this requests pending lead clearance and
  does not prove completed `:large` coverage; do not summarize, weaken, or add a
  pre-review triage or scope-selection round). Omit both `escalation:` and
  `escalated_lenses:` when no reviewer emitted a signal.
- **Review routing:** Honor an explicit task review scope first, then an
  explicit route scope override (even under `lite` or `off`). Apply 0-cost
  deterministic fast-paths before spawning `review-router:small`:
  `review_phase == "off"` (skip), unpinned `review_phase == "full"` (direct
  4-lens `:large` `full`, retiring the legacy lead scope pause), `plain` folder,
  explicit caller/task/route override, `Mandatory full: yes`, `PureDocsRange`,
  or unchanged-scope `Retry:`. Otherwise (under `review_phase == "lite"`),
  commit the candidate after edits and verification pass, spawn read-only
  `review-router:small` with a compact packet (`Caller: worker`,
  `Target: <base>..<head>` + ticket stem, `diff --stat`, changed files, Route
  Facts, existing knobs), and execute its decision:
  - `skip`: no code reviewers; on a code-bearing branch the router records a
    `routed_skip` receipt via `{{.McpNamespace}}/review.receipt` before
    returning; log `matched_rules` and `rationale` under `omitted:`.
  - `lite`: one-pass `code-review-lite` (no re-review), plus
    `code-review-performance:medium` in parallel when the router includes
    `performance`.
  - `selective`: dispatch the router's targeted `:large` lenses in parallel (up
    to two rounds); when your worker tier clamps `:large`, directly emit
    `escalation:` and `escalated_lenses:` from those selective lenses.
  - `full`: `code-review-correctness:large`, `code-review-fit:large`,
    `code-review-test:large`, and `code-review-performance:large` in parallel (up
    to two rounds).
  Carry `matched_rules` and executed `lenses` into your report for
  `## AI Context` and `Pre-Review:` mapping (`selective` `:large` / `full` →
  `full`, `lite` → `lite`, `skip` → `skip`).
