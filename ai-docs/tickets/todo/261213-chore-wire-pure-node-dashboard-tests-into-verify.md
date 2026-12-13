---
title: 비브라우저 대시보드·화이트보드 순수 Node 테스트(376개) 고아 트리아지 및 npm run verify 단일 러너 통합
related:
  261213-feat-frontend-visibility-lifecycle-and-companion-decoupling: originating dogfood surprise where 19 VRM/relay regressions were missed by routine verification and caught only by a manual sweep
  261213-epic-frontend-structural-perf-and-authoring-contract: shares frontend verification posture and routine per-ticket verification rules
---

# Wire Non-Browser Dashboard and Whiteboard Pure-Node Test Suites into `npm run verify`

## Background

During implementation of `261213-feat-frontend-visibility-lifecycle-and-companion-decoupling`, 19 regressions in VRM/relay Node tests were missed by `npm run verify` and untagged `go test`, and were discovered only via a manual base-vs-HEAD sweep across non-browser Node test files.

An inventory at `develop` (`5c0cc0ac7630`) found **376** non-browser pure-Node test files across `agents-plugin-tool/internal/wsdashboard/` and `agents-plugin-tool/internal/wswhiteboard/` (`*.test.js` and `testdata/*.test.cjs`, excluding `*.browser.cjs`):

| Scope | Total | `npm run verify` | Go `untagged` | Go `-tags heavy` | Go `-tags browser` | Completely Orphaned |
|---|---:|---:|---:|---:|---:|---:|
| `internal/wsdashboard/*.test.js` | 156 | 0 | 0 | 0 | 60 | **96** |
| `internal/wsdashboard/testdata/*.test.cjs` | 210 | 0 | 0 | 3 | 161 | **46** |
| `internal/wswhiteboard/` (`*.test.cjs` + `testdata/*.test.cjs`) | 10 | 0 | 6 | 0 | 2 | **2** |
| **Total** | **376** | **0** | **6** | **3** | **223** | **144** |

Why **367 of 376** pure-Node suites (97.6%) are skipped during routine frontend work:

1. **`agents-plugin-tool/frontend/package.json:7-13`**: `npm run verify` runs `tsc`, `node --test "src/**/*.test.ts"` (matching `tsconfig.test.json:4`), and `npm run contract` (`TestFrontendSourceContract`). It runs **0** `wsdashboard` or `wswhiteboard` `.test.js`/`.test.cjs` suites.
2. **`agents-plugin-tool/internal/wsdashboard/browser_tag_guard_test.go:14-115`** (introduced in `7c4f35ff3d`): `TestBrowserTagGuard` forbids any default-buildable (`untagged`) `wsdashboard/*_test.go` from invoking `node`. As a result, 223 fast pure-Node/VM tests share `//go:build browser` (plus `testing.Short()` skips in `board_snap_deck_test.go:11-26` and `ci-test-shard.sh:574`) with 45–60 minute Playwright/Chromium suites.
3. **`ai-docs/manuals/testing.md:272-313`**: Routine per-ticket frontend verification runs `npm run verify`, `frontendcontract`, and untagged Go tests while excluding unfiltered `go test -tags browser`, leaving both the 223 `browser`-tagged pure-Node suites and the 144 manually-unregistered orphaned suites unexecuted.
4. **144 completely orphaned files**: Because Go wrappers are registered manually per file (except `ticketmap_model_test.go:26`'s glob), 96 `wsdashboard/*.test.js` files (including 38 `frontend-companion*`/VRM suites — even `frontend-companion-vrm-spawn.test.js`, which `frontend/src/lib/companion-state-machine/stage-spawn-integration.test.ts:137` explicitly cites as renderer coverage), 46 `wsdashboard/testdata/*.test.cjs` files, and 2 `wswhiteboard/testdata/*.test.cjs` files (`mermaid-lint-oracle.test.cjs`, `pill-hold.test.cjs`) have no test runner at all.

## Decisions

- **(3793)=a — Integrate pure-Node suites into `npm run verify` via a single Node runner with orphan triage and an orphan-detection guard (post-shipping):**
  - Triage all 144 orphaned non-browser Node test files (`wsdashboard/*.test.js`, `wsdashboard/testdata/*.test.cjs`, `wswhiteboard/testdata/*.test.cjs`) by running them live under `node --test` to classify each into passing (wire directly), failing due to real regression (fix or split out), or genuinely obsolete/retired (remove).
  - Wire the non-browser pure-Node suites under `agents-plugin-tool/internal/wsdashboard/` and `agents-plugin-tool/internal/wswhiteboard/` into `agents-plugin-tool/frontend/package.json` (`npm run verify`) through a unified Node runner without spawning Chromium/Playwright or changing Go build tags.
  - Add an automated orphan-detection guard in the verification path so any newly added `*.test.js` or `*.test.cjs` file (excluding `*.browser.cjs`) cannot silently go unexecuted.
  - Keep Playwright/Chromium browser tests (`*.browser.cjs` and `*_browser_test.go`) gated behind `//go:build browser`.
  - **Rejected:** Option B (splitting Go `-tags node` vs `-tags browser` with Go glob runners) — rejected to avoid Go build-tag and CI shard churn and the overhead of spawning hundreds of separate `node` subprocesses from `go test`.
  - **Rejected:** Option C (keeping the pipeline unchanged and logging backlog only) — rejected because routine frontend verification currently misses 97.6% of pure-Node dashboard/whiteboard tests.

## Constraints

- **Post-shipping schedule:** Do not block or enter the active shipping cut; prepare and promote after the current shipping release settles.
- **Wall-clock budget guardrail (non-regression on inner-loop latency):** Routine `npm run verify` must stay fast (seconds, not minutes) and must not compound the existing 20–40 minute Go `-race` / Playwright test wait times. Pre-`ready/` triage must measure both total parallel `node --test` wall-clock time and per-file slow outliers, prune genuinely obsolete/redundant tests instead of blindly keeping dead weight, and settle (1) an explicit wall-clock cap for routine `npm run verify` (quarantining slow outliers or splitting changed-scope fast mode vs. full sweep if needed) and (2) retiring duplicate Go `//go:build browser` per-file `node` subprocess wrappers so overall verification time decreases rather than stacks.
- **Pre-`ready/` settlement required:** Before promoting this ticket from `todo/` to `ready/`, run a live `node --test` triage and timing pass across the 144 orphaned files (and the 223 `browser`-tagged pure-Node files) and settle (via Open Decision Queue / `ticket-handler`) the exact disposition of:
  1. Any pre-existing failing or obsolete suites discovered during live triage (fix in-scope vs. prune/retire vs. separate bug ticket).
  2. The routine `npm run verify` wall-clock cap, handling of slow per-file outliers, and whether the 3 `-tags heavy` pure-Node suites (`agents-island.test.cjs`, `capsules.test.cjs`, `composer-inline.test.cjs`) stay excluded based on measured runtime.
  3. Whether existing `//go:build browser` Go wrappers that only shell out to pure-Node suites (`frontend_node_suites_test.go`, etc.) are retired once `npm run verify` covers them so CI/full-suite time drops rather than duplicates work.
- **Keep `TestBrowserTagGuard` and Chromium isolation intact:** Default untagged `go test ./internal/wsdashboard/...` must continue to pass without requiring `node` or Chromium.
- **Implementation Conventions (read before editing matching paths):**
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)

## Phases

### Phase 1: Triage Orphaned Suites, Wire Pure-Node Runner into `npm run verify`, and Add Orphan Guard

1. **Live triage of the 144 orphaned pure-Node test files** (96 `internal/wsdashboard/*.test.js`, 46 `internal/wsdashboard/testdata/*.test.cjs`, 2 `internal/wswhiteboard/testdata/*.test.cjs`) against the current `develop` baseline:
   - Execute `node --test` over all orphaned files and record pass/fail status, runtime, and failure cause for every non-passing file.
   - Apply the confirmed triage dispositions (wire passing suites, fix in-scope regressions, remove genuinely retired/superseded suites).
2. **Unified pure-Node runner in `agents-plugin-tool/frontend/package.json`:**
   - Add a dedicated Node test runner script invoked by `npm run verify` that discovers and executes all non-browser pure-Node `*.test.js` / `*.test.cjs` suites under `agents-plugin-tool/internal/wsdashboard/` and `agents-plugin-tool/internal/wswhiteboard/` (excluding `*.browser.cjs` and any explicitly documented exclusions settled before `ready/`).
   - Measure total `npm run verify` wall-clock runtime and ensure it remains fast enough for routine per-ticket verification.
3. **Automated orphan-detection guard:**
   - Add a check executed as part of `npm run verify` (or `internal/frontendcontract`) that scans `internal/wsdashboard/` and `internal/wswhiteboard/` for `*.test.js` and `*.test.cjs` files (excluding `*.browser.cjs`) and fails if any file is neither executed by the pure-Node runner nor listed in an explicit, justified exclusion list.
4. **Documentation update:**
   - Update `ai-docs/manuals/testing.md` (Routine per-ticket frontend verification section) to reflect that `npm run verify` now covers both `frontend/src/**/*.test.ts` and all pure-Node dashboard/whiteboard test suites.
5. **Verification:**
   - `npm run --prefix agents-plugin-tool/frontend verify` passes with 0 failures and executes the integrated pure-Node suites plus the orphan guard.
   - Adding a temporary unregistered `*.test.cjs` file causes the orphan guard to fail; removing it restores green.
   - `go test -count=1 ./internal/frontendcontract/...` and untagged `go test -count=1 ./internal/wsdashboard/... ./internal/wswhiteboard/...` (including `TestBrowserTagGuard`) pass cleanly.
