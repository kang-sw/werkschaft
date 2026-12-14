---
title: "JS·TS·Playwright 공용 로컬/CI 테스트 타임아웃 헬퍼 및 정적 가드 도입"
parent: 261214-epic-unified-ci-test-criteria-and-wait-ratchet
blocked-by:
  - 261214-feat-unified-go-test-wait-criteria-and-static-guards
related:
  261214-refactor-hot-package-test-wait-migration: Go hot-package wait migration sibling
---

# Unified JS/TS/Playwright Local vs CI Test Timeout Helper and Static Guard

## Background

`TestTestwaitRatchet` scans only Go `*_test.go` files, leaving non-Go test suites completely unguarded. A codebase audit found widespread hardcoded short timeouts and fixed sleeps across JS/TS and Playwright test harnesses:
- **Playwright `*.browser.cjs` / `*.mjs` harnesses:** `>= 80` calls hardcoding `setDefaultTimeout(5000..15000)` without `CI` scaling, per-call `{ timeout: 4000..15000 }`, and `>= 100` fixed `page.waitForTimeout(...)` sleeps across `>= 20` files.
- **`agents-plugin-tool/frontend/src/**/*.test.ts`:** hardcoded `node:test` `{ timeout: 5000 }` options (`ext-chat/core.test.ts`, `lib/window-camera.test.ts`, `remote-chat/adapter-commit-reconnect.test.ts`, `remote-chat/adapters.test.ts`) and real `setTimeout` polling/sleeps (`overview-agents.test.ts`).
- **`agents-plugin-tool/desktop/test/`:** `runtime-harness.cjs` (one of the 18 forensic `v0.55.7..develop` flakes) plus explicit `{ timeout: 15000 / 30000 }` options in `daemon-publish.test.cjs` and `update-portable.test.cjs`.

## Decisions

- **(3950), (3951), (3952) Shared Local vs CI timeout helper + static guard for JS/TS/Playwright:**
  - Introduce a shared, zero-dependency JS/TS helper (importable from CJS `.cjs`, ESM `.mjs`, and TS `.test.ts`) exposing unified Local vs CI wait budgets (mirroring Go's Local `1m` / CI `3m` causal wait philosophy with `WS_TEST_WAIT_TIMEOUT` override, and bounded browser-action defaults where appropriate).
  - Add an automated static guard (integrated into `internal/frontendcontract` or `npm test` / `wsrsrc` contract tests so it runs in default CI) that blocks NEW hardcoded short `setDefaultTimeout(<=15000)`, fixed `page.waitForTimeout(...)` sleeps, raw `setTimeout` polling in tests, and `node:test { timeout: <=15000 }` options, with a frozen baseline for any deferred legacy browser scripts and explicit escape hatches for fake clocks / intentional timeout-error tests / negative-quiescence comments.
  - Migrate high-risk `frontend/` `.test.ts`, `desktop/test/`, and Playwright `.browser.cjs`/`.mjs` harnesses onto the shared helper and causal Playwright locators/`waitForFunction` conditions.
  - *Rejected:* Keeping non-Go harnesses outside automated enforcement (leaves `>=180` hardcoded timeout/sleep sites and `.cjs` flake recurrence unguarded).

## Constraints

- **Compatibility tier: T0** (test helpers, static contract checks, and test suites only; zero runtime bundle impact).
- Must work identically across macOS, Linux, and Windows (`node --test` and Playwright Chromium runs) with zero extra npm dependencies.
- Follow `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/testing.md`, and `env.playwright-local-path` conventions (including ESM `createRequire` and `IsolateSandboxedIframes` caveats where relevant).

## Phases

### Phase 1: Shared JS/TS/Playwright Timeout Helper, Static Guard, and Core Suite Migration

1. Create the shared Local/CI test timeout helper usable across `frontend/src/**/*.test.ts`, `desktop/test/*.test.cjs`, and `internal/**/testdata/*.browser.cjs` / `scripts/*.mjs`.
2. Add the automated static ratchet test catching hardcoded `<=15s` `setDefaultTimeout`, fixed `page.waitForTimeout(...)` sleeps, and hardcoded short `node:test` `{ timeout }` options, with frozen baseline support for any remaining legacy browser scripts.
3. Migrate `frontend/src/**/*.test.ts` (`{ timeout: 5000 }` and `overview-agents.test.ts` sleeps), `desktop/test/` (`runtime-harness.cjs` and process-test timeouts), and the Playwright `.browser.cjs`/`.mjs` suites (burning down `setDefaultTimeout` and fixed `waitForTimeout` sleeps).
4. Update `ai-docs/manuals/frontend-authoring.md` and `ai-docs/manuals/testing.md` to reference the live JS/TS/Playwright helper and static guard.

**Verification:**
- `npm test` in `agents-plugin-tool/frontend/` and `agents-plugin-tool/desktop/`.
- `go test -count=1 ./internal/frontendcontract/... ./internal/wsrsrc/...` verifying the new static guard passes and fails on injected violations.
- Targeted Playwright browser tests (`go test -tags browser ...`) on migrated `.browser.cjs` files.
