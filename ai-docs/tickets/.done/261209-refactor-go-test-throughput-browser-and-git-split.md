---
title: "Go 테스트 스루풋 개선 — 230개 브라우저 테스트 opt-in 분리 및 TestImplMerge 가짜 Git 분할"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: d372935584de76b6
completed: 2026-12-10
---

# Go Test Throughput Refactor — Opt-In Browser Test Tagging and Fake-Git Split for TestImplMerge

## Background

An audit of slow `ws/exec.locked` Go test runs on macOS revealed two structural throughput bottlenecks that regularly consume 6–13 minutes of lock time per run and stall parallel worker throughput:

1. **`internal/wsdashboard` (12–13 min wall time):** Contains ~230 `*_browser_test.go` files (plus default-on browser/client tests such as `audit_rows_client_test.go:8-21`), 367 `exec.Command*` test call sites, and 193 minute-scale `context.WithTimeout` sites. The 230 browser-named files are eligible in the default build, but browser execution depends on prerequisites and skip guards; for example, companion browser tests skip when `WS_PLAYWRIGHT_MODULE` is unset (`agents-plugin-tool/internal/wsdashboard/companion_settings_browser_test.go#L54-L56`). A file count does not establish a suite or Chromium launch count.
2. **`internal/mcp` (`TestImplMergeRefusals` / `TestImplMergeRelease*`, 6m 43s wall time):** 24 test cases (`git_merge_test.go:82, 122, 164, 223, 283, 319, 399`) use real temporary Git repositories, with `mergeFixture` already caching environment-keyed templates, copying each fixture and refreshing its index, and falling back to fresh initialization when caching is unavailable (`agents-plugin-tool/internal/mcp/git_merge_test.go#L29-L62`, `agents-plugin-tool/internal/mcp/git_test_fixtures_test.go#L254-L260`) and spawn ~12+ synchronous `git` subprocesses per refusal path (`wsgit/git.go:33-60`, `git_merge.go:177-310`, `occupied_root.go:17-34`, `worktree_tools.go:190-214`, `server_sessions.go:335-351`). Pure diagnostic/policy refusal branches do not need real `git` process churn for every matrix cell.

Note: Immediate fixture network/env isolation (`wspricingcache` outbound `models.dev` fetch, `WS_*`/`WERKSCHAFT_*` leakage, `stream_ws_test.go` deadlines, and `cmd/ws-mcp/lock_remote_prune_test.go` bounded `<-release`) is already being landed separately as a surgical hotfix (`impl/develop/fix-wsdashboard-test-isolation`) and is out of scope here.

## Decisions

- **(2656) Split test throughput cleanup into a dedicated ticket separate from Lock Monitor observability and immediate fixture isolation:** Handle structural build-tag gating of the ~230 browser acceptance tests (with explicit CI/pre-CI wiring so CI never silently drops browser coverage) and the `TestImplMerge*` fake-`wsgit.Runner` matrix split in this dedicated ticket.
  - *Rejected:* Bundling the 230-file browser test gating and CI script changes into an ad-hoc delegate or into the Lock Monitor UI feature ticket (rejected due to cross-cutting CI/test blast radius).
- **(2666) CI coverage parity means today's browser selection, not new Playwright provisioning:** "Zero silent CI coverage loss" requires every CI and pre-CI selector that compiles and runs browser/Node-client tests today to keep compiling and running exactly that set under the opt-in tag, with existing prerequisite skip guards (e.g., `WS_PLAYWRIGHT_MODULE` unset) unchanged. This ticket does not provision Playwright/Chromium in CI. Announced by `261130-feat-test-suite-lite-heavy-split` Decisions: "Browser-harness execution proof runs on w5090; CI keeps its current Playwright posture."
  - *Rejected:* Provisioning Playwright in CI so every browser test executes there - reverses the 261130 decision and exceeds this ticket's test-selection scope.
- **Compatibility Tier: T0 (transparent):** Test-only and CI-invocation refactor; zero production binary, MCP, store, or protocol changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Zero silent CI coverage loss:** Every CI workflow (`.github/workflows/*`) and pre-CI verification script (notably `agents-plugin-tool/scripts/ci-test-shard.sh`, whose full selectors already inject `-tags=heavy` for discovery and execution; `agents-plugin-tool/scripts/ci-test-shard.sh#L155-L155`, `agents-plugin-tool/scripts/ci-test-shard.sh#L368-L390`) that previously ran browser tests MUST explicitly enable the opt-in browser test tag/flag so macOS, Linux, and Windows CI keep the same browser/Node-client test selection they compile and run today (parity per (2666); no new Playwright provisioning).
- **Keep real-Git coverage for actual merge semantics:** When splitting `TestImplMerge*` onto a fake `wsgit.Runner`, preserve a focused real-Git integration subset covering actual merge commit creation, conflict detection, occupied-root/worktree checks, and ledger interaction.
- Follow `ai-docs/manuals/testing.md` (event-driven sync, CI-aware bounded waits, zero arbitrary sleeps).
- Follow `ai-docs/manuals/performance.md` and `policy.exec-locked-lane-discipline` (`lane: "lite"` for targeted unit tests, `lane: "default"` for full-package race runs).

## Prior Art

- Slow-test audit evidence: `internal/wsdashboard/*_browser_test.go` (e.g., `companion_clip_mark_spawn_browser_test.go:110-115`, `remote_chat_e2e_browser_test.go:341-347`, `settings_combobox_browser_test.go:85-92, 168-175`), `audit_rows_client_test.go:8-21`.
- Merge test matrix: `agents-plugin-tool/internal/mcp/git_merge_test.go:29-62, 82-399`, `git_test_fixtures_test.go:254-260`, `agents-plugin-tool/internal/wsgit/git.go:33-60`.

## Prior Decisions

- c23a1c59f3 (2026-12-09, commit): "Owner settled (2656)=a (2-ticket split alongside immediate surgical test-isolation fix)." — bearing: supports
- 0da5c45284 (2026-12-05, commit): "The observed timeout was cumulative integration-test runtime, not an unbounded holder stall." — bearing: constrains
- 261130-feat-test-suite-lite-heavy-split (2026-11-30, Decisions): "Browser-harness execution proof runs on w5090; CI keeps its current Playwright posture." — bearing: constrains (reconciled by (2666))

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/*_browser_test.go, audit_rows_client_test.go; agents-plugin-tool/internal/mcp/git_merge_test.go; .github/workflows/*; agents-plugin-tool/scripts/ci-test-shard.sh; ai-docs/manuals/testing.md |
| scope.surface | internal | Test and CI selection only; Decisions exclude production API changes |
| scope.new_public_symbol | no | Existing wsgit.Runner is reused; no production export is planned |
| scope.new_type_contract | no | Existing RunGit(context.Context, string, ...string) signature in agents-plugin-tool/internal/wsgit/git.go#L17-L19 |
| scope.test_surface | existing | Existing dashboard browser/client tests and agents-plugin-tool/internal/mcp/git_merge_test.go; no new test file required by the phase |
| complexity.reuse_points | confirmed | Read wsgit.Runner, mergeInterceptRunner (git_merge_test.go#L212-L221), cached mergeFixture and shard lane_tag selection |
| complexity.side_effect_risk | high | Build tags can silently remove tests from discovery, execution or shared-helper builds |
| risk.correctness | high | Fake Git must preserve refusal diagnostics and real merge semantics; current intercept runner still falls through to real Git |
| risk.fit | moderate | Browser tagging must compose with existing heavy/lite and timing constraints and shard-owned tags |
| risk.test | high | 230 browser-named files plus Node clients need inventory accounting and prerequisite-aware execution evidence |
| risk.security_or_contract | moderate | CI/release coverage selection is a contract; no production wire or store change is planned |

## Phases

### Phase 1: Opt-In Browser Test Build Tag (with Full CI Wiring) and `TestImplMerge*` Fake-Git Matrix Split

1. **Opt-in build tag for `internal/wsdashboard` browser/Playwright suites:**
   - Inspect existing build tags, `.github/workflows/*`, and `agents-plugin-tool/scripts/ci-test-shard.sh` (existing full/heavy and lite tag ownership: `agents-plugin-tool/scripts/ci-test-shard.sh#L368-L390`) to choose/reuse the canonical tag (e.g., `//go:build browser`).
   - Gate all `*_browser_test.go` files and browser/Node-spawning client tests (such as `audit_rows_client_test.go`) behind that opt-in build tag so default `go test ./internal/wsdashboard` runs only fast Go unit/HTTP/handler tests (target: well under 1 minute, zero Chromium/Node spawns).
   - Update all relevant CI workflows and local pre-CI scripts to explicitly run browser tests with `-tags browser` (and document the command in `ai-docs/manuals/testing.md`) so zero browser coverage is lost in CI or pre-CI checks.
2. **Split `TestImplMerge*` refusal/policy matrix onto a fake `wsgit.Runner`:**
   - Introduce or reuse a deterministic fake `wsgit.Runner` for `internal/mcp/git_merge_test.go` so pure refusal, diagnostic formatting, review-watermark, release-boundary, and policy-gate matrix cases execute in-memory without spawning temporary Git repositories or hundreds of `git` subprocesses.
   - Retain a compact real-Git integration test subset in `git_merge_test.go` that exercises real `git` merge, conflict refusal, and worktree/branch transitions end-to-end.
3. **Verification:**
   - Measure and verify `go test -race ./internal/wsdashboard` (default tag, fast unit pass, zero browser spawns) via `ws/exec.locked` (`lane: "default"`, `WS_*` stripped).
   - Run targeted browser smoke verification with `-tags browser` (e.g. `-run 'TestAuditRowsClient|TestSettingsCombobox'` on `lane: "lite"`) to confirm the opt-in tag compiles and passes cleanly.
   - Measure and verify `go test -race -run 'TestImplMerge' ./internal/mcp` (confirming dramatic wall-time reduction from ~6m43s while keeping full refusal + real-Git integration coverage).
   - Prove selection parity (2666): the test-name list from `go test -list . ./internal/wsdashboard` on the pre-change base equals the list from the post-change build with the browser tag (plus whatever tags each CI shard selector passes), and each changed CI/pre-CI selector passes the browser tag. Record the before/after wall times of both measured commands in the Result, since the Background timings are audit-reported and not re-measured.
   - Run `go vet ./internal/wsdashboard ./internal/mcp` and `go vet -tags browser ./internal/wsdashboard`.

### Result (b23a308257) - 2026-12-10

Landed on `impl/develop/mom-quilt-dash` (`f867e57e95..b23a308257`):

- `7c4f35ff3d`: new opt-in `browser` build tag in `internal/wsdashboard`. 350 files are tagged in place: all 233 `*_browser_test.go` files, plus 117 files whose tests all spawn Node. Existing OS constraints are conjoined, for example `browser && (linux || darwin)`. 70 mixed files were split, and their Node-spawning tests and private helpers moved into `<stem>_browser_test.go`. In total 666 tests are gated on every OS. `trackerBlock` and `dashboardJSBlock` moved into untagged fixture files because tests that stay in the default build still use them. The new `TestBrowserTagGuard` (`browser_tag_guard_test.go`) fails when a `*_browser_test.go` file lacks the tag, or when a default-buildable file calls `exec.LookPath("node")` or `exec.Command*` with node. A file is default-buildable when it builds on darwin, linux or windows with only platform tags set; custom tags such as `heavy`, `timing` and `browser` count as unset. Heavy- and timing-tagged files are unchanged. The two `TestDaemonScreenshotTier{B,C}*` tests reach Node through the production Playwright render path, so they moved as well. No production code changed.
- `4ba13181ab`: `scripts/ci-test-shard.sh` now uses `-tags=heavy,browser` for full selectors and `-tags=browser -short` for lite. The tags apply to discovery, `-list`, execution, batches and both `verify` lanes. `internal/wsrsrc/ci_contract_test.go` pins both lanes. `ai-docs/manuals/testing.md` (new "Browser tests" section and the lane-tag paragraph) and `ai-docs/manuals/ws-mcp.md` are updated. The workflow file needs no change, because every CI Go test entry point goes through the script. The lite job's direct race step targets tests that stay in the default build.
- `b23a308257`: `internal/mcp/git_merge_fake_git_test.go` adds a strict in-memory `wsgit.Runner`. It matches exact argv, records every call, supports occurrence hooks, and fails on any unscripted command. The pure refusal and policy cells now run on it: OverrideScope, Refusals, ReleaseCollectsSafetyFindings, ReleaseContainmentAndRefs, ReleaseRawDiagnosticAndFinalRecheck, ReleaseRejectsChangedTipsAndMissingOIDs, and the refusal half of ReleaseAcknowledgement. Real Git still covers merges and merge-commit parents (all four Acknowledgement cells), the review ledger (ReleaseReviewEvidence), MCPRoundTrip, all 6 tag-shadow cells, NoFF/Cleanup, conflict, tolerant-worktree, held-elsewhere, dispatch, and the occupied-root and worktree-advisory tests. No test was removed and no assertion was weakened.

Verification ran locally on the Home Mac with `WS_*`/`WERKSCHAFT_*` stripped. w5090 was skipped because it is unreachable from the Home Mac. Timings come from compiled `-race` test binaries, compile excluded, on `exec.locked` lane default. The after-runs overlapped other helper jobs.

| Check | Base | After |
|---|---|---|
| default `go test -race ./internal/wsdashboard` | 1487s, rc 0, 6716 RUN, 318 SKIP | 1409s, rc 0, 6028 RUN, 7 SKIP, **0 Node invocations** (PATH `node` shim) |
| `go test -race -run TestImplMerge ./internal/mcp` | 12s, 100 RUN | 10s, 100 RUN (`go test` package time 11.4s); converted cells went from 0.4–2.1s to ≤0.02s each |

- Selection parity (2666) held in two forms:
  - Static per-GOOS inventories for darwin, linux and windows: `-tags browser` equals base default, and `-tags heavy,browser` equals base `heavy`, apart from the additive `TestBrowserTagGuard`.
  - Real darwin `go test -list`: 3731/3740 original names match.
  - The mcp inventories are unchanged: darwin/linux 2459, windows 2458.
- `go vet ./internal/wsdashboard ./internal/mcp` and `go vet -tags browser ./internal/wsdashboard`: rc 0, 0 warnings. The leaf vet matrix also passed: 12 combinations across darwin/linux/windows and none/browser/heavy/heavy,browser/timing/timing,browser.
- Browser smoke, `-tags browser -run 'TestAuditRowsClient|TestSettingsCombobox'`, passed. TestAuditRowsClient passed (24 JS cases). TestSettingsComboboxBrowser skipped because `WS_PLAYWRIGHT_MODULE` was unset; that guard is unchanged. TestBrowserTagGuard passed, and a negative mutation made it fail as expected.
- `bash scripts/ci-test-shard.sh verify` reported OK for full and lite (97 packages, no gaps or duplicates). `TestCI` and the full `internal/wsrsrc` suite passed. Removing `browser` from either lane fails the contract test.
- `go test ./internal/wstestutil` (testwait ratchet) passed with 0 baseline rows changed. The broader `-run 'Merge|OccupiedRoot|Watermark' ./internal/mcp` passed.
- Lite review (code-review-lite plus code-review-performance:medium) reported no Critical, Important or Minor findings.

Findings and residuals:

- On this host the 666 gated tests cost only 76.5s of the base run, because 306 of them skip when Playwright is not provisioned. Tests common to both runs took 1406s before and 1404s after. Default wall time is therefore dominated by Go-only tests, for example TestAuditCaptureKeepsUpDuringALongSearch at 77s, TestAuditLiveRingCutAndStaleCursors at 45s and TestBandRegionsSitAroundTheMessageBox at 35s. The change achieves the structural goal of zero Node/Chromium spawns in the default build. It does not meet the "well under 1 minute" target, which needs a separate follow-up on slow Go-only dashboard tests. The saving is larger on hosts where Playwright is provisioned.
- The audit's 6m43s TestImplMerge figure did not reproduce here; the base was already 12s.
- One after-timing attempt of TestImplMerge hit a 180s outer job timeout inside unchanged real-Git cells while the full dashboard `-race` run loaded the machine. The retry passed without code changes.
- The production files `pageview_band.go` and `plan_usage_history.go` had pre-existing `gofmt -l` drift. They were left untouched as out of scope.


## Resolution (2026-12-10)

browser build tag gates 666 Node/Playwright wsdashboard tests (default build spawns no Node); CI shard lanes pass heavy,browser / browser with parity; TestImplMerge refusal matrix runs on a strict fake wsgit.Runner with a real-Git subset retained. Residual: default wsdashboard runtime is dominated by Go-only tests (follow-up).
