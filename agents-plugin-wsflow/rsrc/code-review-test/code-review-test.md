---
description: Review test coverage, assertions, fixtures, and regression protection.
kind: render
delegates: true
role: reviewer
tier: medium
tier-role: code-review-test
tier-parent: review:*
includes:
  - code-reviewer
variables:
  - RoleModel
---
# Code Review — Test Partition

Assigned partition: **Test** (general reviewer contract appended below). Review whether the test suite actually validates the claimed behavior.

## Checklist

1. **Tautological assertions** — assertions whose expected value is derived
   from the implementation under test (e.g. `assert result == impl(input)`
   where `impl` is the code being tested).
2. **Unreachable assert paths** — assertions inside code paths that can
   never execute under any input.
3. **Mock integrity** — mocks that bypass the code under test entirely,
   or that stub away the very behavior being validated.
4. **Coverage** — for a blocking finding, identify the changed contract
   or behavior left unverified, including an unrecorded behavior change
   (the contract changed and no executable record came with it), or the
   specific candidate regression the existing tests would miss.
5. **Test isolation** — tests must not share mutable state or depend on
   execution order.
6. **Realistic non-false-positive fixtures** — when the diff changes a
   heuristic, filter, detector, or circuit-breaker, verify that test fixtures
   include a corpus of realistic negative or benign inputs that should not
   trigger it (not only synthetic positive cases), so false-positive
   regressions do not pass unchecked. Skip for changes that do not touch such
   logic.

## Out of scope

- Runtime performance, idle burn, or scaling regressions -> Performance partition.
- Implementation logic and error handling -> Correctness partition.
- Test naming, file organization, fixture style -> Fit partition.
