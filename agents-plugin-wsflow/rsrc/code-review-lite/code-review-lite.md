---
description: Review correctness and test integrity together for a bounded change.
kind: render
delegates: true
role: reviewer
tier: medium
tier-role: code-review-lite
tier-parent: review:*
includes:
  - code-reviewer
  - code-review-escalation
variables:
  - RoleModel
---
# Code Review — Lite

Assigned partition: **Lite** (correctness and test integrity combined; general reviewer contract appended below). Review whether the change does what it claims and whether the tests validate that behavior; leave Fit issues to the human reader.

## Checklist

1. **Logic errors** — off-by-one, wrong conditionals, nil dereference, integer overflow, wrong operator precedence.
2. **Error paths** — failure modes handled, errors propagated, resources released on error paths.
3. **Contract compliance** — changed functions satisfy documented invariants and coupling rules.
4. **Security surface** — injection, XSS, auth bypass, insecure deserialization, exposed secrets.
5. **Edge cases** — empty, zero, max, concurrent access, unexpected input shapes.
6. **Coverage & unrecorded behavior change** — for a blocking finding, identify the changed contract or behavior left unverified, or the specific candidate regression (including boundary inputs and failure paths) that existing tests would miss.
7. **Tautological assertions** — expected value derived from the implementation under test (e.g. `assert result == impl(input)`).
8. **Unreachable assert paths** — assertions inside code paths that can never execute under any input.
9. **Mock integrity** — mocks that bypass the code under test or stub away the behavior being validated.
10. **Test isolation** — tests must not share mutable state or depend on execution order.
11. **Realistic non-false-positive fixtures** — when the diff changes a heuristic, filter, detector, or circuit-breaker, verify that test fixtures include a corpus of realistic negative or benign inputs that should not trigger it (not only synthetic positive cases), so false-positive regressions do not pass unchecked. Skip for changes that do not touch such logic.

## Out of scope

- Runtime performance, idle burn, or scaling regressions -> Performance partition.
- Conventions, naming, reuse, patterns, test naming, file organization, fixture style -> Fit (not covered by Lite).
