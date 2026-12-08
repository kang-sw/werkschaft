# Implementation Playbook

## Verification

Project test strategy and plan annotations (TDD/post-implementation/manual)
take precedence. Choose test order to suit the change; default to affected
tests and build checks, broadening for integration risk or unresolved failures.
Find commands in `AGENTS.md`, project manuals, or legacy `ai-docs/_index.md`.
For documentation-only work, run checks covering the edited docs; report when
no applicable suite exists.

Reuse passing evidence while its covered source inputs (code, tests,
dependencies, build configuration, and generated inputs) are unchanged.
Read the full output before claiming pass.

Diagnose failures before editing: fix broken implementation in code, stale
expectations or fixtures in tests, and infrastructure at its source. Recover
only the affected changes when needed. A second failure with the same root
cause in this session stops the run; report it to the caller.

Resolve introduced warnings, including in affected downstream files. A scoped
suppression needs a one-line reason. Pre-existing warnings in untouched,
unaffected files are out of scope.

## Scope and escalation

Structural deviations (missing file/type/function or differing interface)
escalate before proceeding; adapt cosmetic differences and note them in the
report. Escalate to the user at top level or the lead when delegated.
Report documentation that caused a wrong assumption discovered in code.
Record non-obvious invariants, ordering, lifecycle, and cross-module decisions
in commit `## AI Context`.

For delegated repetitive edits, supply target paths, a before/after example,
success criteria, and a bail-out condition. Choose direct editing or delegation
by scope and cost; on failure report the affected files and scoped recovery.
