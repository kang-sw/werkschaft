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
    integration, review sweeps, or CI.
  - **Match the surface:** For pure frontend/UI/style/locale/doc changes, run
    applicable frontend/asset or document checks and only directly affected
    backend contract tests, if any; do not run unfiltered backend race suites.
  - **Keep tests independently runnable:** Every new or edited test must run in
    isolation (single test/file filter) with self-contained setup and no order or
    shared-state dependence.

  For docs-only changes, run checks covering the edited docs; report when no
  applicable suite exists.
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
- When a required existing dependency or contract is broken, follow Worker
  Protocol → Broken ticket contract (`blocked / revise`). This excludes files
  you are creating; adapt renamed or moved paths and routine local differences
  yourself and note them under `decisions:`. Escalate unresolved policy, scope,
  or contract ambiguity, and a second failure with the same root cause in the same run.
- Record non-obvious invariants, ordering constraints, or cross-module
  contracts in commit `## AI Context`, and note any misleading documentation
  you discovered in your completion report.
