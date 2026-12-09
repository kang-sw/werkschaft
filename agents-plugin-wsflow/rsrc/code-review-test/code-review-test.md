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
4. **Coverage** — for a blocking finding, identify the changed behavior
   left untested or the specific candidate regression the existing tests
   would miss.
5. **Test isolation** — tests must not share mutable state or depend on
   execution order.

## Out of scope

- Runtime performance, idle burn, or scaling regressions -> Performance partition.
- Implementation logic and error handling -> Correctness partition.
- Test naming, file organization, fixture style -> Fit partition.
