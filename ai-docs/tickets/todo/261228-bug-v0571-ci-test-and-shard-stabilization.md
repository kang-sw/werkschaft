---
title: "v0.57.1 릴리즈 게이트 CI·테스트·샤드 안정화 (Windows·Ubuntu lite·Mac 브라우저·승인 타이머)"
status: todo
type: bug
created: 2026-12-28
updated: 2026-12-28
---

# Stabilize `v0.57.1` Release-Gate CI, Cross-Platform Tests, and Shard Budgets

## Context

`.github/workflows/ws-mcp-release.yml:263-299` enforces a hard pre-existing green `ws-mcp CI verdict` (all Ubuntu + Windows shards) on the exact tagged commit SHA (`head_sha=${TAG_SHA}`). Independent release-gate runs on `develop` (`0b0a3748156d` / `460a7bc3ffa2`: GHA runs `52199861098`, `52207779806`, `52213081956`, and full 8/8 Home Mac gate `id:stargazerextentslightlybarricade`) found **zero regressions in user-facing features** and **5/5 `:large` review lenses CLEAR**, but exposed:
1. One minor real production defect exposed as a Windows fake-timer deadlock (`TestRequestApprovalCapsUndeliveredDenialsPerRequester` in `internal/wsagent/request_approval.go:440-442`).
2. Five deterministic Windows `TEST_ONLY` failures (file sharing violation on open `.part`, closed-handle `os.ErrClosed`, Windows Python UTF-8 overlay env, 8.3 short temp path mismatch, `filepath.Clean` slash mismatch).
3. Five Go test synchronization/contention failures (`TestCompactHintDurableHeldRecordRestartEmitsHint`, `TestPiRPCEffortRunnerSilentRevokedDuringRestore`, `TestOpenRouterProbeDebounceAndDelayedPiRotation`, `TestDeliverCronSteersMidTurnAndDrainsWhenIdle`, `TestConcurrentAgentsTierAndResolverWritesNoLostWrites`).
4. Two pre-existing browser test synchronization failures (Mac S01 `TestBoardPopupComposerBrowser`, Mac S02 / Ubuntu `TestRailHoverUpdatesBrowser`).
5. Three structural CI capacity/cold-start bottlenecks that fail standalone even with zero test flakes:
   - Single-job Ubuntu `lite all` hits the `840s` shard deadline (`843s`) even when all 3 flakes pass in `0.02–0.05s`.
   - Cold Go module downloads eat the `180s` `go test -list` discovery watchdog (`ci-test-shard.sh:916`) on Windows `wsdashboard-0`.
   - Six standalone Windows shards (`mcp-3`, `mcp-5`, `rest-0`, `wsagent-1`, `wsagent-4`, `ws-mcp-0`) exceed the `840s` shard deadline.

## Decisions

- `(9941)` Cut `v0.57.1` from `develop` once the release gate clears, deferring in-flight `v0.57.2` work (`a`).
- `(9954)` Exclude `long-ubuntu` / `long-windows` long-tests (`long_tests=false`) from the `v0.57.1` release gate (`a`).
- `(9973)` Keep `v0.57.1` on linear `develop` atop verified `460a7bc3ffa2` (+ Docs `site/` + this stabilization change), holding `v0.57.2` merges off `develop` until `v0.57.1` cuts (`a`).

## Open Decision Queue

Last ID: (10021)

- (10018) [open] [technical] Fix `noticeApproval` stage-exit check in product (`agents-plugin-tool/internal/wsagent/request_approval.go:440-442`, `if !s.at(rec, stage) { return }`) plus deterministic fake-timer wait (`request_approval_limits_test.go:69-70`) over a test-only workaround (which cannot free `requesterOpenCap` while fenced and would leave a real minor lingering-approval production defect in `v0.57.1`).
- (10019) [open] [technical] Keep `WS_SHARD_DEADLINE_SEC=840`, add an explicit `Download Go modules` step (`ci_retry.py run go-mod-download -- go mod download`, `timeout-minutes: 5`) + `WS_SHARD_DISCOVERY_TIMEOUT_SEC=360` compile headroom, split Ubuntu `lite` into a 4-leg matrix (`mcp`, `wsagent`, `wsdashboard`, `ws-mcp+rest`) preserving job id `lite` (gating `wsdev`/python/fixtures/race on `matrix.lite == 'rest'`), and expand Windows shards `22->27` (`mcp 6->8`, `wsagent 5->7`, `ws-mcp 2->3`, `rest 3->4` with a real 4-way pinned `rest` map) over raising the `840s` deadline (which conflicts with locked `18m` step / `25m` job / `30m` retry contracts in `ci_contract_test.go`).
- (10020) [open] [technical] Fold all 12 verified pre-existing `TEST_ONLY` fixes (5 deterministic Windows, 5 Go race/contention, 2 browser sync S01+S02) into this single stabilization ticket over deferring non-Windows flakes (since Ubuntu `lite` and browser reds block or flake the same `v0.57.1` release tag CI verdict).
- (10021) [open] [announced] Track as standalone 3-phase bug ticket `261228-bug-v0571-ci-test-and-shard-stabilization` (T0 transparent: internal approval-notice stage exit, test fixes, and CI workflow/shard wiring only; no cross-version MCP/wire/store/manifest contract change), promoted locally to `ready/` on Office PC and handed off to Home Main `구현 B` (Slot 3 reserved) + ThinkPad Windows native verify per `(9973)`.

## Constraints

- **Compatibility tier:** T0 transparent (no MCP tool, `/mcp` hello, on-disk store, tracker event, or manifest surface change).
- **Convention:** `ai-docs/manuals/testing.md` (unified `wstestutil.Wait*` waits, no raw sleeps/tickers/`Now().Add` loops, no new ratchet baselines, `TestWindowsTestStaticGuards` & `TestTestwaitRatchet` green, condition-based Playwright waits, lockstep CI/shard/docs pins).
- **Convention:** `ai-docs/manuals/performance.md` (no added hot-path I/O or process spawns; keep production `wsconfig` `lockTimeout` at `10s`).
- **Convention:** `ai-docs/manuals/release-compatibility.md` (preserve `ws-mcp-release.yml` verdict contract by keeping `lite` job id unchanged and keeping every job `success`/`skipped`).
- **Convention:** `ai-docs/manuals/shipped-surface-boundary.md` (no downstream-incompatible changes).
- **Strict honesty on `openrouter_probe_test.go:515`:** do NOT silently mask `:515` (`pc==2` inside debounce); add the post-`:510` settle + `pc==1` diagnostic and verify under `-race -count` whether `:515` exposes a real debounce bypass (fix it if real).
- **Do NOT touch `long-ubuntu` / `long-windows`** (excluded per `(9954)`).
- **Keep `WS_SHARD_DEADLINE_SEC=840`**, `18m` step timeout, and `25m` job timeout contracts intact.

## Phases

### Phase 1: Product Approval-Notice Fix & 10 Go Cross-Platform / Sync Test Fixes

1. **Product + deterministic test fix (`TestRequestApprovalCapsUndeliveredDenialsPerRequester`):**
   - `agents-plugin-tool/internal/wsagent/request_approval.go:440-442`: in `noticeApproval`, immediately after the success/withdrawn return, add `if !s.at(rec, stage) { return }` so early delivery failures before `due()` (e.g. `enterMigrationInput` fence error) exit cleanly when the stage has already advanced (`approvalConsumed`), fulfilling `noticeApproval`'s contract at `:430-432` and preventing lingering records in `s.open`. Verify no approval/curl test depends on retries after stage advance.
   - `agents-plugin-tool/internal/wsagent/request_approval_limits_test.go:69-70`: add `f.timers.awaitArmed(t, curlNoticeRetryMin, denied+1)` between `:69` and `:70` so the race is deterministically exercised.
2. **Five deterministic Windows `TEST_ONLY` fixes:**
   - `agents-plugin-tool/internal/wsdashboard/scenery_place_cache_test.go:130-133,260` (`TestSceneryPlaceCacheLimits`): in test helper `d.read`, read `entry.Info().Size()` for `.part` files only (avoiding Windows sharing violation on open `DELETE`-shared handles) while preserving `os.ReadFile` for completed files (`:189`, `:209`).
   - `agents-plugin-tool/internal/wsdashboard/scenery_place_routes_life_test.go:151,197` (`TestSceneryPlaceHTTPLifecycle`, `TestSceneryPlaceHTTPStuckReaders`): update closed-directory assertions to handle Windows `Stat` behavior on closed `*os.File` (e.g. asserting `errors.Is(dir.Close(), os.ErrClosed)` or platform-safe closed check; verify on Windows).
   - `agents-plugin-tool/internal/execjob/worker_exec_env_test.go:96-101` (`TestWorkerExecOverlayEnv/lead`): include `PYTHONUTF8=1` and `PYTHONIOENCODING=utf-8` (injected by `windows_exec.go:42-55`) in the expected env map on Windows.
   - `agents-plugin-tool/cmd/ws-mcp/hosted_cli_test.go:108` / `remote_mail_test.go:828,834,837-838` (`TestRemoteMailCutoverWake`): canonicalize the temp directory once (`wstestutil.CanonicalTempDir`) so Windows 8.3 short paths (`RUNNER~1`) match `EvalSymlinks`-normalized `MintLead` roots.
   - `agents-plugin-tool/internal/wsdashboard/rail_stopped_live_test.go:181,184` (`TestRailStoppedLive/child_propagation`): use `filepath.FromSlash("/project")` consistently for both fixture repo key/`Path` and `doc.Workspaces` lookup to match `pageview_rail_build.go:170` `filepath.Clean`.
3. **Five Go sync / race / contention `TEST_ONLY` fixes:**
   - `agents-plugin-tool/internal/wsagent/werk_test.go:162-170`, `compaction_hint_pending_test.go:436-437` (and check twins `compaction_hint_test.go:370-371`, `werk_compaction_test.go:76-77`): add a pre-`Start` hook on `fleet.start` calling `installWerkSummary` before `Start` (matching production `cmd/ws-mcp/dashboard.go:384` -> `StartDaemon`) to eliminate unwired cut-resume compaction timeouts and `r.opts.TierRoles` data races.
   - `agents-plugin-tool/internal/wsagent/pirpc_effort_runner_test.go:527-529` (and check twin `pirpc_degeneration_router_test.go:367-372`): accept either legitimate terminal (`TurnFailed` or `TurnInterrupted "router worker stopped"`) while keeping assertions on `prompts==1`, no thinking change, and one accepted restore.
   - `agents-plugin-tool/internal/wsdashboard/openrouter_probe_test.go:510-522` (`TestOpenRouterProbeDebounceAndDelayedPiRotation`): replace `:519-522` with `wstestutil.Wait` waiting for probe 2 to settle (`pc == 2 && !st.probing && st.lastProbe.UnixMilli() == f.clock.Load()`) fixing `:543`, and add post-`:510` settle + `pc == 1` diagnostic; run repeated `-race` verification to confirm whether `:515` reproduces (if a real debounce bypass reproduces, fix it in product).
   - `agents-plugin-tool/internal/wsagent/cron_seams_test.go:94-101` (`TestDeliverCronSteersMidTurnAndDrainsWhenIdle`): replace single-shot `wsinbox.Drained` read with `wstestutil.Wait*` / `eventually` polling until an entry with `Entry.Cron != nil && Entry.Cron.ID == "cron-aa11" && Entry.Steer` is present.
   - `agents-plugin-tool/internal/wsconfig/resolver.go:14` & `scope_more_test.go:247,289,324` (`TestConcurrentAgentsTierAndResolverWritesNoLostWrites`): make `lockTimeout` a package `var` (keeping production default `10s`) and give the 32-writer Windows lock-contention stress tests a wider acquire budget with `t.Cleanup` restore while verifying `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` remain clean.

### Phase 2: Pre-Existing Browser Test Sync Fixes (S01 & S02)

- `agents-plugin-tool/internal/wsdashboard/testdata/board-popup-composer.browser.cjs:182` (`TestBoardPopupComposerBrowser`, S01): add `await page.locator('.bpc-pop[data-no-voice="0"] .bpc-mic').waitFor({ state: 'visible' });` immediately before `verifyVoiceGeometry(page)` so async `/api/voice/capabilities` finishes before width measurement.
- `agents-plugin-tool/internal/wsdashboard/testdata/rail-hover.browser.cjs:119-126` (`TestRailHoverUpdatesBrowser`, S02): add `window.dispatchEvent(new Event('blur'));` inside the fake-hide `evaluate` block so `clearWindowFocus` sets `suppressFocusUntilInput` like a real window hide without emitting hidden `visibilitychange` (clears both Mac S02 and hosted Ubuntu browser red).

### Phase 3: CI Workflow, Shard Expansion, Module Pre-Download, and Lockstep Contracts/Docs

- **Explicit Go module pre-download & discovery compile headroom:**
  - In `.github/workflows/ws-mcp-ci.yml` (`test` job after `:337-341` and `lite` job after `:467-471`), add a `Download Go modules` step (`timeout-minutes: 5`): `python scripts/ci_retry.py run go-mod-download -- go mod download`.
  - Set `WS_SHARD_DISCOVERY_TIMEOUT_SEC: "360"` in the `Run tests` env (`ws-mcp-ci.yml:358+`) to cover cold build-cache `go test -list` compilation without colliding with `test_ci_test_shard.py:194`.
  - Update `ci_retry` command table rows in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go:2701-2708`.
- **4-leg Ubuntu `lite` matrix (preserving job id `lite`):**
  - Convert `.github/workflows/ws-mcp-ci.yml:435+` `lite` job to a 4-leg `fail-fast: false` matrix: `{lite: "mcp", args: "mcp"}`, `{lite: "wsagent", args: "wsagent"}`, `{lite: "wsdashboard", args: "wsdashboard"}`, `{lite: "rest", args: "ws-mcp+rest"}`, running `bash scripts/ci-test-shard.sh lite ${{ matrix.args }}` with `WS_SHARD_DEADLINE_SEC=840`.
  - Gate extra `lite` steps (`wsdev`, python contracts, fixtures, race) on `if: matrix.lite == 'rest'` and set artifact name to `ws-mcp-ci-lite-${{ matrix.lite }}`.
  - Keep job id `lite` unchanged so `verdict` and `ws-mcp-release.yml` require zero changes.
  - Optionally add a 4-leg `lite` partition check beside `verify_shards` in `scripts/ci-test-shard.sh:1378-1399`.
  - Update `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go:716-717` (name/run strings + assert matrix covers `lite all` exactly once) and `ai-docs/manuals/testing.md:304,505`.
- **Windows shard expansion (`22 -> 27` legs, `WS_SHARD_DEADLINE_SEC=840` unchanged):**
  - Expand Windows matrix (`ws-mcp-ci.yml:144-165`) and `windows_shard` workflow_dispatch options (`:64-85`): `mcp` `6 -> 8`, `wsagent` `5 -> 7`, `ws-mcp` `2 -> 3`, `rest` `3 -> 4` (`wsdashboard` stays `6`).
  - Implement a real **4-way pinned `rest` map** in `agents-plugin-tool/scripts/ci-test-shard.sh:236-302` (balanced across the 4 buckets rather than falling back to 2-way on `count != 3`):
    - bucket 0: `wswhiteboard`, `wsholdergo`, `wsmeta`, `wsext`
    - bucket 1: `wsreview`, `wsrsrc`, `wslock`, `wsremoterelay`, `wstracker`
    - bucket 2: `wsrationalecache`, `wsremote`, `wsauditstore`, `wsdoc`, `wslockhistory`, `holderhub`
    - bucket 3: `wsindex`, `execjob`, `wsgit`, `wsrationale`, `wsi18n`
  - Update all lockstep pins in `scripts/ci-test-shard.sh` (`:43-45`, `:1360-1399` `rest4` verification, `:1401` `mcp:8, cmd/ws-mcp:3, wsagent:7`, `:1428`), `internal/wsrsrc/ci_contract_test.go` (`:107` / `:671` fake inventory `>= 8`, `:288-309` & `:456-475` 4-way rest union/bucket tests, `:648` matrix list, `:662` options check), `scripts/test_ci_test_shard.py:590` (`wsagent/5 -> wsagent/7`), and `ai-docs/manuals/testing.md:293-295`.

## Verification

- `go test -race -count=10` on all modified Phase 1 Go tests (`request_approval`, `compaction_hint_pending`, `pirpc_effort_runner`, `openrouter_probe`, `cron_seams`, `wsconfig` concurrent writes) passes with 0 failures.
- Native Windows verification (ThinkPad / Windows runner) of all 5 Windows `TEST_ONLY` fixes + `TestRequestApprovalCapsUndeliveredDenialsPerRequester` + `TestConcurrentAgentsTierAndResolverWritesNoLostWrites` passes.
- Targeted browser tests (`go test -tags browser -run 'TestBoardPopupComposerBrowser|TestRailHoverUpdatesBrowser' ./internal/wsdashboard`) pass across repeated runs.
- CI contract & shard script verification passes: `go test ./internal/wsrsrc/...` (including `ci_contract_test.go`, `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`), `bash scripts/ci-test-shard.sh verify_shards`, and `pytest` / Python fixture suite for `scripts/test_ci_test_shard.py`.
- Full `ws-mcp CI` workflow run (`long_tests=false`, all Ubuntu `lite` 4 legs + all 27 Windows legs + `verdict`) completes green with zero deadline (`rc=124`) timeouts.
