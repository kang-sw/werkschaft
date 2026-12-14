---
title: "레거시 Playwright·JS 테스트 베이스라인 및 Go browser 서브프로세스 타임아웃 소거"
parent: 261214-epic-unified-ci-test-criteria-and-wait-ratchet
blocked-by:
  - 261214-feat-js-ts-playwright-unified-test-timeout-and-guard
related:
  261214-refactor-legacy-go-testwait-baseline-burndown: sibling Go testwait-baseline burn-down
---

# Legacy Playwright, Frozen JS Baseline, and Go `//go:build browser` Subprocess Timeout Burn-Down

## Background

Per owner decision `(4034)=a`, `261214-feat-js-ts-playwright-unified-test-timeout-and-guard` lands the Day-1 enforcement fence (`internal/wstestutil/js/testwait.{cjs,mjs,d.mts}` helper, pure-Go `TestJSTestwaitRatchet`, 100% of `frontend/src/**/*.test.ts`, 100% of `desktop/test/`, and a representative Playwright smoke set) while freezing pre-existing legacy JS/Playwright debt in the ratchet baseline TSV and deferring Go `//go:build browser` subprocess timeouts to this dedicated follow-up ticket.

Three deferred surfaces remain to burn down under `261214-epic-unified-ci-test-criteria-and-wait-ratchet`:
1. **Bulk legacy Playwright specs & inline browser strings:** `~100` `setDefaultTimeout` calls, `~495` per-call `{ timeout }` options, and `~748` fixed `waitForTimeout(...)` sleeps across `128` `.cjs` files (`internal/**/*.browser.cjs`, `internal/**/testdata/*.cjs`, `scripts/*.mjs`) plus inline Playwright JS strings in `internal/wsdashboard/*_browser_test.go` and `internal/wswhiteboard/wref_appearance_test.go`.
2. **Frozen legacy JS VM & script test baselines:** Pre-existing `TestJSTestwaitRatchet` baseline hits across `157` `internal/wsdashboard/*.test.js` files, `internal/wsagent/testdata/pi-native-payload-identity.test.mjs`, and `desktop/scripts/` (`*.test.{js,cjs}`, `test-*.cjs`, `smoke-*.cjs`, `runtime-manifest-e2e.cjs`).
3. **Go `//go:build browser` subprocess `context.WithTimeout` sites (`101` sites):** Because `TestTestwaitRatchet` excludes `//go:build browser` files from its `context.WithTimeout` guard and `TestJSTestwaitRatchet` only inspects JS/TS strings, new or legacy hardcoded `context.WithTimeout` calls in `//go:build browser` Go wrapper tests currently fall outside both ratchets and can silently truncate a `3m` CI Playwright wait when the Go wrapper uses a shorter literal timeout (e.g. `2m`).

## Decisions

- **(4034)=a Dedicated follow-up burn-down split from Day-1 fence:**
  - Keep bulk legacy Playwright, frozen JS baseline, and `101` Go `//go:build browser` subprocess `context.WithTimeout` migration in this dedicated follow-up ticket rather than expanding `261214-feat-js-ts-playwright-unified-test-timeout-and-guard` into a ~200+ file rewrite.
  - Close the coverage gap for Go `//go:build browser` subprocess `context.WithTimeout` sites by unifying them onto `wstestutil` local/CI-aware budgets (ensuring wrapper context budgets comfortably wrap `waitBudgetMs()` / `suiteBudgetMs()` on CI) and extending static guard coverage so new hardcoded `context.WithTimeout` calls in `//go:build browser` files cannot slip past both `TestTestwaitRatchet` and `TestJSTestwaitRatchet`.
  - Follow `(4031)=a` and `(4032)` escape hatches (`waitBudgetMs`, `suiteBudgetMs`, `shortTimeoutMs`, `waitUntil`, `applyDefaultTimeouts`, shared named constant + `// testwait:allow-negative <reason>`, `// testwait:allow <reason>`).
  - *Rejected:* Leaving `//go:build browser` Go wrappers permanently outside both static guards (allows new short wrapper timeouts to truncate `3m` CI Playwright waits); deleting legacy Playwright specs instead of migrating them to causal waits.
- **Compatibility tier: T0 transparent.**
  - Test helpers, test suites, ratchet baselines, and static contract checks only; zero production runtime or wire impact.

## Constraints

- **Required manuals:**
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
- **Targeted Playwright execution discipline (`(3807)=a`):** Verify migrated Playwright specs in targeted `-run` batches using configured `exec.lock_profiles` or local Chromium (`WS_PLAYWRIGHT_MODULE` / `env.playwright-local-path`), never via unfiltered all-browser sweeps in one lock.
- **Host-neutrality (`(3909)=a`):** Never hardcode machine-specific SSH/lock profile names in code, tests, tickets, or manuals; reference configured `exec.lock_profiles` generically.
- **Zero stale ratchet rows:** Every migrated file must remove its corresponding rows from the `TestJSTestwaitRatchet` baseline TSV in the same change so the baseline monotonically shrinks to zero (or only explicitly owner-approved permanent exclusions).

## Prior Art

- `261214-feat-js-ts-playwright-unified-test-timeout-and-guard` (`internal/wstestutil/js/testwait.{cjs,mjs,d.mts}`, `internal/frontendcontract` `TestJSTestwaitRatchet` & baseline TSV).
- `261214-feat-unified-go-test-wait-criteria-and-static-guards` (`internal/wstestutil` `WaitContext`, `WaitDeadline`, `TestTestwaitRatchet`).
- `261214-refactor-legacy-go-testwait-baseline-burndown` (phased baseline burn-down pattern).

## Phases

### Phase 1: Frozen Legacy JS VM/Script Baseline Burn-Down and Go `//go:build browser` Subprocess Timeout Unification & Guard

#### Goals
1. **Burn down frozen non-Playwright JS baseline hits:**
   - Migrate pre-existing `TestJSTestwaitRatchet` baseline hits in `agents-plugin-tool/internal/wsdashboard/*.test.js` (`157` files), `agents-plugin-tool/internal/wsagent/testdata/pi-native-payload-identity.test.mjs`, and `agents-plugin-tool/desktop/scripts/` onto `internal/wstestutil/js/testwait.{cjs,mjs}` or causal waits / sanctioned escape hatches (`// testwait:allow-negative <reason>` / `// testwait:allow <reason>`), deleting their baseline TSV rows.
2. **Unify `101` Go `//go:build browser` subprocess `context.WithTimeout` sites and close the ratchet gap:**
   - Replace hardcoded `context.WithTimeout` literals across `//go:build browser` Go wrapper tests with a `wstestutil` local/CI-scaled browser-subprocess context budget (ensuring CI wrappers never truncate `3m` Playwright waits).
   - Extend static guard coverage (`TestTestwaitRatchet` or a companion `//go:build browser` AST pass) so new hardcoded `context.WithTimeout` / `WithDeadline` literals in `//go:build browser` Go tests are rejected automatically.

#### Verification
- `go test -count=1 ./internal/frontendcontract/... ./internal/wstestutil/...` passes with zero stale baseline rows and rejects injected `//go:build browser` literal `context.WithTimeout` regressions.
- Migrated `internal/wsdashboard/*.test.js`, `pi-native-payload-identity.test.mjs`, and `desktop/scripts/` tests pass under `node --test` / `go test`.

### Phase 2: Bulk Legacy Playwright Harness (`*.browser.cjs`, `testdata/*.cjs`, Inline Browser JS) Burn-Down

*Depends on Phase 1's landed `### Result` (and `261214-feat-js-ts-playwright-unified-test-timeout-and-guard`).*

#### Goals
1. Migrate the remaining `~100` `setDefaultTimeout`, `~495` per-call `{ timeout }`, and `~748` fixed `waitForTimeout(...)` calls across `128` `.cjs` Playwright files (`internal/**/*.browser.cjs`, `internal/**/testdata/*.cjs`, `scripts/*.mjs`) plus inline Playwright JS strings in `internal/wsdashboard/*_browser_test.go` and `internal/wswhiteboard/wref_appearance_test.go` onto `applyDefaultTimeouts`, `waitBudgetMs`, `suiteBudgetMs`, `waitUntil`, causal Playwright locator/DOM assertions, or sanctioned `// testwait:allow-negative <reason>` escape hatches where proving absence of change.
2. Remove all migrated legacy Playwright rows from the `TestJSTestwaitRatchet` baseline TSV so the baseline reaches zero (or documents any explicitly approved permanent exclusions).

#### Verification
- `go test -count=1 ./internal/frontendcontract/... ./internal/wstestutil/...` passes with the JS/Playwright ratchet baseline burned down cleanly.
- Targeted `go test -tags browser -run ...` verification passes for migrated Playwright test groups across `internal/wsdashboard`, `internal/wswhiteboard`, and companion/capture harnesses using host-neutral configured test execution.
