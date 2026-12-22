---
description: Review logic, error handling, concurrency, and edge cases for correctness.
kind: render
delegates: true
role: reviewer
tier: large
tier-role: code-review-correctness
tier-parent: review:*
includes:
  - code-reviewer
  - code-review-escalation
variables:
  - RoleModel
---
# Code Review — Correctness Partition

Assigned partition: **Correctness** (general reviewer contract appended below). Review whether the implementation does what it is supposed to do.

## Checklist

1. Logic errors: off-by-one, incorrect conditionals, nil dereference, integer overflow, wrong operator precedence.
2. Error paths: real failures produce visible errors or diagnostics instead of silent drops or skips (apply the shared **Added or tightened guards** gate and **Severity** guard-cost rule); resource retention -> Performance partition.
3. Contract compliance: changed functions satisfy documented invariants and coupling rules.
4. Security surface: injection, XSS, authentication bypass, insecure deserialization, or exposed secrets **introduced or worsened by this diff**; do not run a standing sweep for hardening the surrounding code never had.
5. Edge cases: empty, zero, max, unexpected inputs, and concurrency bugs (deadlock, lost update, torn read) reachable under the spec or surrounding bar; lock hold time, contention, and throughput -> Performance partition.

## Out of scope

- Runtime performance, idle burn, scaling regressions, and resource retention on error paths -> Performance partition.
- Conventions, naming, reuse, patterns, and post-change call-site pattern/naming consistency -> Fit partition.
- Assertion validity, test coverage (except shared Gate 3 non-vacuous verification on stateful transitions), unrecorded behavior change, and mock integrity -> Test partition.
