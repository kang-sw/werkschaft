---
title: "v0.57.1 릴리즈 게이트 CI·테스트·샤드 안정화 (Windows·Ubuntu lite·Mac 브라우저·승인 타이머)"
related:
  261226-feat-browser-playwright-sweep-lane-and-skip-visibility: landing order; its unlanded Phase 3 edits ws-mcp-ci.yml, ci_contract_test.go and testing.md, and (9973) holds it until v0.57.1 cuts
  261213-chore-wire-pure-node-dashboard-tests-into-verify: landing order; edits ci-test-shard.sh, ci_contract_test.go and testing.md after v0.57.1 cuts
  261214-epic-unified-ci-test-criteria-and-wait-ratchet: related only; owns the wait-ratchet criteria applied here
  261123-bug-ws-windows-test-env-failures: related only; a different set of native-Windows test failures
  261130-feat-test-suite-lite-heavy-split: predecessor (done); made lite a separate always-run CI job
type: bug
created: 2026-12-28
updated: 2026-12-28
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 43c28012df506fbd
sage-review-completeness-reviewed: 43c28012df506fbd
promoted: 2026-12-28
completed: 2026-12-28
---

# Stabilize `v0.57.1` Release-Gate CI, Cross-Platform Tests, and Shard Budgets

## Context

`.github/workflows/ws-mcp-release.yml:263-299` enforces a hard pre-existing green `ws-mcp CI verdict` (all Ubuntu + Windows shards) on the exact tagged commit SHA (`head_sha=${TAG_SHA}`). Independent release-gate runs (GHA runs `52199861098` and `52207779806` at `0692c38cd911`, `52213081956` at `b5292ebe6899`, all on `ci-verify/261226-browser-ci`, which is `develop` `0b0a3748156d` plus the unlanded hosted-browser CI work; no full CI run exists yet for `460a7bc3ffa2`; and full 8/8 Home Mac gate `id:stargazerextentslightlybarricade`) found **zero regressions in user-facing features** and **5/5 `:large` review lenses CLEAR**, but exposed:
1. One minor real production defect exposed as a Windows fake-timer deadlock (`TestRequestApprovalCapsUndeliveredDenialsPerRequester` in `internal/wsagent/request_approval.go:440-442`).
2. Five deterministic Windows `TEST_ONLY` failures (file sharing violation on open `.part`, closed-handle `os.ErrClosed`, Windows Python UTF-8 overlay env, 8.3 short temp path mismatch, `filepath.Clean` slash mismatch).
3. Five Go test synchronization/contention failures (`TestCompactHintDurableHeldRecordRestartEmitsHint`, `TestPiRPCEffortRunnerSilentRevokedDuringRestore`, `TestOpenRouterProbeDebounceAndDelayedPiRotation`, `TestDeliverCronSteersMidTurnAndDrainsWhenIdle`, `TestConcurrentAgentsTierAndResolverWritesNoLostWrites`).
4. Two pre-existing browser test synchronization failures (Mac S01 `TestBoardPopupComposerBrowser`, Mac S02 / Ubuntu `TestRailHoverUpdatesBrowser`).
5. Three structural CI capacity/cold-start bottlenecks that fail standalone even with zero test flakes:
   - Single-job Ubuntu `lite all` hits the `840s` shard deadline (`rc=124`) in all three runs, including run `52207779806`, where no lite test failed.
   - Cold Go module downloads eat the `180s` `go test -list` discovery watchdog (`ci-test-shard.sh:916`) on Windows `wsdashboard-0` (run `52207779806`: discovery `rc=124` after `182s`). `mcp` discovery took `141-167s` in the same runs.
   - Six standalone Windows shards (`mcp-3`, `mcp-5`, `rest-0`, `wsagent-1`, `wsagent-4`, `ws-mcp-0`) exceed the `840s` shard deadline. `mcp-0` (`52213081956`) and `wsagent-2` (`52199861098`, `52213081956`) exceed it too.
   - A second cause also returns `rc=124`: the 30-minute retry cutoff, counted from run start (`WS_TEST_RETRY_DEADLINE`, `ci_retry.py:26-34`, `ci_go_retry.py:149-154,228-231`). `rest-0` in `52213081956` failed `TestConcurrentAgentsTierAndResolverWritesNoLostWrites` and stopped `711s` into its shard, and `wsdashboard-5` in `52199861098` failed `TestSceneryPlaceHTTPStuckReaders` and stopped at `635s`. Both ended after the cutoff, so their retries had no time left. Shard expansion does not fix this cause: Windows legs already started 12-14 minutes after job creation in `52213081956`, and more legs can start later. Removing the test failures does fix it. `rest-0` did use the full `840s` in `52207779806`.

## Decisions

- `(9941)` Cut `v0.57.1` from `develop` once the release gate clears, deferring in-flight `v0.57.2` work (`a`).
- `(9954)` Exclude `long-ubuntu` / `long-windows` long-tests (`long_tests=false`) from the `v0.57.1` release gate (`a`).
- `(9973)` Keep `v0.57.1` on linear `develop` atop verified `460a7bc3ffa2` (+ Docs `site/` + this stabilization change), holding `v0.57.2` merges off `develop` until `v0.57.1` cuts (`a`).
- `(10018)` Fix `noticeApproval` stage-exit check in product (`agents-plugin-tool/internal/wsagent/request_approval.go:440-442`, `if !s.at(rec, stage) { return }`) plus deterministic fake-timer wait (`request_approval_limits_test.go:69-70`) (`ok`).
  - Rejected: a test-only workaround, which cannot free `requesterOpenCap` while fenced and would leave a real minor lingering-approval production defect in `v0.57.1`.
- `(10019)` Keep `WS_SHARD_DEADLINE_SEC=840`, add an explicit `Download Go modules` step (`ci_retry.py run go-mod-download -- go mod download`, `timeout-minutes: 5`) + `WS_SHARD_DISCOVERY_TIMEOUT_SEC=360` compile headroom, split Ubuntu `lite` into a 4-leg matrix (`mcp`, `wsagent`, `wsdashboard`, `ws-mcp+rest`) preserving job id `lite` (gating `wsdev`/python/fixtures/race on `matrix.lite == 'rest'`), and expand Windows shards `22->27` (`mcp 6->8`, `wsagent 5->7`, `ws-mcp 2->3`, `rest 3->4` with a real 4-way pinned `rest` map) (`ok`).
  - Rejected: raising the `840s` shard deadline, which conflicts with locked `18m` step / `25m` job / `30m` retry contracts in `ci_contract_test.go`.
  - `(10022)` The Windows total is `28` legs, not the `27` stated in `(10019)`: `mcp 8 + wsagent 7 + ws-mcp 3 + rest 4 + wsdashboard 6 = 28`. The per-family counts in `(10019)` are unchanged.
    - Rejected: keeping `27`, which would need one family count below its confirmed value.
  - `(10023)` Add the 4-way `rest` map beside the existing 3-way and 2-way maps.
    - Rejected: retiring the older maps, which `ci_contract_test.go` and `test_ci_test_shard.py` pin and which stay valid local selectors.
- `(10020)` Fold all 12 verified pre-existing `TEST_ONLY` fixes (5 deterministic Windows, 5 Go race/contention, 2 browser sync S01+S02) into this single stabilization ticket (`ok`).
  - Rejected: deferring non-Windows flakes, since Ubuntu `lite` and browser reds block or flake the same `v0.57.1` release tag CI verdict.
- `(10021)` Track as standalone 3-phase bug ticket `261228-bug-v0571-ci-test-and-shard-stabilization` (compatibility tier: **T0 transparent** — internal approval-notice stage exit, test fixes, and CI workflow/shard wiring only; no cross-version MCP/wire/store/manifest contract change), promoted locally to `ready/` on Office PC and handed off to Home Main `구현 B` (Slot 3 reserved) + ThinkPad Windows native verify per `(9973)` (`ok`).

## Constraints

- **Compatibility tier:** T0 transparent (no MCP tool, `/mcp` hello, on-disk store, tracker event, or manifest surface change).
- **Convention:** `ai-docs/manuals/testing.md` (unified `wstestutil.Wait*` waits, no raw sleeps/tickers/`Now().Add` loops, no new ratchet baselines, `TestWindowsTestStaticGuards` & `TestTestwaitRatchet` green, condition-based Playwright waits, lockstep CI/shard/docs pins).
- **Convention:** `ai-docs/manuals/performance.md` (no added hot-path I/O or process spawns; keep production `wsconfig` `lockTimeout` at `10s`).
- **Convention:** `ai-docs/manuals/release-compatibility.md` (preserve `ws-mcp-release.yml` verdict contract by keeping `lite` job id unchanged and keeping every job `success`/`skipped`).
- **Convention:** `ai-docs/manuals/shipped-surface-boundary.md` (no downstream-incompatible changes).
- **Landing order:** lands on `develop` before `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` Phase 3 and `261213-chore-wire-pure-node-dashboard-tests-into-verify`, per `(9973)`. All three edit `ci_contract_test.go` and `testing.md`.
- **Strict honesty on `openrouter_probe_test.go:515`:** do NOT silently mask `:515` (`pc==2` inside debounce); add the post-`:510` settle + `pc==1` diagnostic and verify under `-race -count` whether `:515` exposes a real debounce bypass (fix it if real).
- **Do NOT touch `long-ubuntu` / `long-windows`** (excluded per `(9954)`).
- **Keep `WS_SHARD_DEADLINE_SEC=840`**, `18m` step timeout, and `25m` job timeout contracts intact.

## Prior Decisions

- d16f071512 (2026-12-28, commit): "Rejected: dropping old undelivered records, which would lose a denial notice the requester is owed." — bearing: constrains
- 514592d4fc (2026-12-28, commit): "The requester is held awake only until the approved or terminal notice is in its inbox. Stop and close withdraw without a notice." — bearing: supports
- 196701746f (2026-12-19, commit): "Windows matrix/dispatch options move to wsagent 5-way and rest 3-way with strict 840s watchdog." — bearing: supports
- cde3a22d14 (2026-12-16, commit): "initial commands retain their outer timeout even after retry expiry" — bearing: supports
- 6208629801 (2026-12-15, commit): "Retained the gap-free 3-shard lite invocation in Step 5 per (4251)=a" — bearing: supports
- 261130-feat-test-suite-lite-heavy-split (2026-11-30, Decisions): "lite runs as a separate always-run job so the release gate's two allowed long-job skips stay unchanged." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | request_approval.go, resolver.go, about 12 Go test files, 2 browser fixtures, ws-mcp-ci.yml, ci-test-shard.sh, ci_contract_test.go, test_ci_test_shard.py, testing.md |
| scope.surface | cross-module | internal/wsagent, internal/wsdashboard, internal/wsconfig, internal/execjob, cmd/ws-mcp, CI workflow and shard script |
| scope.new_public_symbol | no | lockTimeout stays package-private; noticeApproval keeps its signature |
| scope.new_type_contract | no | no new type; T0 per (10021) |
| scope.test_surface | existing | all named tests, ci_contract_test.go and test_ci_test_shard.py exist |
| complexity.reuse_points | confirmed | s.at, awaitArmed, eventually, wstestutil.Wait, CanonicalTempDir, existing lite selectors and ci_retry.py run |
| complexity.side_effect_risk | moderate | shared test helpers fleet.start and cliHello reach many tests; more CI legs change queueing |
| risk.correctness | moderate | approval notice delivery loop and a possible real probe debounce bypass |
| risk.fit | moderate | workflow, script, contract test and manual pins must change together |
| risk.test | high | fixes target races and Windows-only failures; the new shard split is unproven against the 840s deadline until a full CI run |
| risk.security_or_contract | moderate | request approval broker and the ws-mcp-release.yml verdict contract |

## Phases

### Phase 1: Product Approval-Notice Fix & 10 Go Cross-Platform / Sync Test Fixes

1. **Product + deterministic test fix (`TestRequestApprovalCapsUndeliveredDenialsPerRequester`):**
   - `agents-plugin-tool/internal/wsagent/request_approval.go:440-442`: in `noticeApproval`, immediately after the success/withdrawn return, add `if !s.at(rec, stage) { return }` so early delivery failures before `due()` (e.g. the migration fence error that `r.open` returns through `migrationAdmissionError`, `agent_delivery.go:88-91`) exit cleanly when the stage has already advanced (`approvalConsumed`), fulfilling `noticeApproval`'s contract at `:430-432` and preventing lingering records in `s.open`. No existing approval or curl test relies on a retry after the stage advances (`TestRequestApprovalHoldsUntilTheNoticeIsAccepted` retries with the stage unchanged).
   - `agents-plugin-tool/internal/wsagent/request_approval_limits_test.go:69-70`: add `f.timers.awaitArmed(t, curlNoticeRetryMin, denied+1)` between `:69` and `:70` so the race is deterministically exercised. `awaitArmed` waits for exactly `n` armed timers of that duration; `denied` is 9.
2. **Five deterministic Windows `TEST_ONLY` fixes:**
   - `agents-plugin-tool/internal/wsdashboard/scenery_place_cache_test.go:130-133,260` (`TestSceneryPlaceCacheLimits`): in test helper `d.read`, take the size of `.part` files from `os.Lstat(filepath.Join(d.path, entry.Name()))` instead of reading them (avoiding Windows sharing violation on open `DELETE`-shared handles; `entry.Info()` can report a stale directory-entry size on Windows while the writer's handle is open) while preserving `os.ReadFile` for completed files (`:189`, `:209`).
   - `agents-plugin-tool/internal/wsdashboard/scenery_place_routes_life_test.go:151,197` (`TestSceneryPlaceHTTPLifecycle`, `TestSceneryPlaceHTTPStuckReaders`): update closed-directory assertions to handle Windows `Stat` behavior on closed `*os.File` (e.g. asserting `errors.Is(dir.Close(), os.ErrClosed)` or platform-safe closed check; verify on Windows). On Windows, `(*os.File).Stat` on a closed file returns a `GetFileType` `PathError`, not `os.ErrClosed`. `internal/wsauditstore/idle_unload_test.go:19-27` holds an existing package-local closed check that covers Windows.
   - `agents-plugin-tool/internal/execjob/worker_exec_env_test.go:96-101` (`TestWorkerExecOverlayEnv/lead`): include `PYTHONUTF8=1` and `PYTHONIOENCODING=utf-8` (injected by `windows_exec.go:42-55`) in the expected env map on Windows.
   - `agents-plugin-tool/cmd/ws-mcp/hosted_cli_test.go:108` / `remote_mail_test.go:824,830,835` (`TestRemoteMailCutoverWake`): canonicalize the temp directory once (`wstestutil.CanonicalTempDir`) so Windows 8.3 short paths (`RUNNER~1`) match `EvalSymlinks`-normalized `MintLead` roots. `:108` is `root := t.TempDir()` in the shared `cliHello` helper, so rerun every `cmd/ws-mcp` test that calls `cliHello`.
   - `agents-plugin-tool/internal/wsdashboard/rail_stopped_live_test.go:181,184` (`TestRailStoppedLive/child_propagation`): use `filepath.FromSlash("/project")` consistently for both fixture repo key/`Path` and `doc.Workspaces` lookup to match `pageview_rail_build.go:170` `filepath.Clean`.
3. **Five Go sync / race / contention `TEST_ONLY` fixes:**
   - `agents-plugin-tool/internal/wsagent/werk_test.go:162-170`, `compaction_hint_pending_test.go:436-437` (and check twins `compaction_hint_test.go:370-371`, `werk_compaction_test.go:76-77`): add a pre-`Start` hook on `fleet.start` calling `installWerkSummary` before `Start` (matching production, where `cmd/ws-mcp/dashboard.go:384` calls `SetCompactionSummary` before `StartDaemon` at `:476`) to eliminate unwired cut-resume compaction timeouts and `r.opts.TierRoles` data races. The same start-then-install order also appears at `compaction_hint_pending_test.go:411-412`, `live_token_surfaces_test.go:367-370`, `compaction_turn_cut_test.go:566-567` and `werk_compaction_test.go:213-215`, and after `werkHarness` (which calls `fleet.start` at `werk_test.go:203`) at `werk_compaction_summary_test.go:77,211` and `werk_compaction_overflow_test.go:172,211`; check each one.
   - `agents-plugin-tool/internal/wsagent/pirpc_effort_runner_test.go:527-529` (and check twin `pirpc_degeneration_router_test.go:367-372`): accept either legitimate terminal (`TurnFailed` or `TurnInterrupted "router worker stopped"`) while keeping assertions on `prompts==1`, no thinking change, and one accepted restore. The `f.result` helper (`pirpc_effort_fixture_test.go:888-897`) matches one exact status and error, so read the receipt directly.
   - `agents-plugin-tool/internal/wsdashboard/openrouter_probe_test.go:510-522` (`TestOpenRouterProbeDebounceAndDelayedPiRotation`): replace `:519-522` with `wstestutil.Wait` waiting for probe 2 to settle (`pc == 2 && !st.probing && st.lastProbe.UnixMilli() == f.clock.Load()`) fixing `:543`, and add post-`:510` settle + `pc == 1` diagnostic; run repeated `-race` verification to confirm whether `:515` reproduces (if a real debounce bypass reproduces, fix it in product). The probe counter increments at probe entry (`:61-73`), so `pc == 2` alone does not mean the probe settled. Read `st` under `s.mu`. The debounce check is `openrouter_probe_schedule.go:185-193`; besides a completed probe (`openrouter_probe_exec.go:283`), `clearOpenRouterKeyStateIfNoEligibleSourceLocked` (`openrouter_probe.go:239`) also writes `lastProbe`, resetting it to zero.
   - `agents-plugin-tool/internal/wsagent/cron_seams_test.go:94-101` (`TestDeliverCronSteersMidTurnAndDrainsWhenIdle`): replace single-shot `wsinbox.Drained` read with `wstestutil.Wait*` / `eventually` polling until an entry with `Entry.Cron != nil && Entry.Cron.ID == "cron-aa11" && Entry.Steer` is present.
   - `agents-plugin-tool/internal/wsconfig/resolver.go:14` & `scope_more_test.go:247,289,324` (`TestConcurrentAgentsTierAndResolverWritesNoLostWrites`): make `lockTimeout` a package `var` (keeping production default `10s`) and give the lock-contention stress tests (32 writers at `:324`, 16 writers at `:247` and `:289`) a wider acquire budget with `t.Cleanup` restore (size it from a native Windows run and record the value in the Result) while verifying `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` remain clean.

### Result (3d097ae79533) - 2026-12-28

- Landed Windows-safe fixture paths/environment and closed-directory assertions; unfinished cache entries use metadata size and must report positive bytes. Summary wiring now runs before Runner.Start through fixture hooks; cron drain and revoked router checks retain their causal/terminal contracts.
- Fixed obsolete approval-notice retries by leaving a stage after failed delivery when it is no longer current. The caps test synchronizes both ancestor and retry waits; removing the product guard failed the control 3/3. Earlier missing-prompt failures were inferred from the run sequence: only the control failure text was retained, so the commit message's stronger attribution is not independently established.
- Kept production config lock acquisition at 10s. The three serial stress tests restore a 60s test-only budget with cleanup. Native Windows measured Set project/global 2.40s/1.85s, Unset 2.57s/2.46s, mixed writers 3.81s/3.38s (package 16.667s); retained 60s for loaded CI headroom. Probe settling reads state under the mutex; no product debounce bypass reproduced, so product probe code is unchanged.
- Verification: wsl-build targeted race count=10 passed all changed Phase 1 tests, plus CLI callers and static guards. The wsagent evidence consists of 14 tests in the first run and the repaired caps test in the second run, not one combined run. Config three-test race count=10 passed (90 including subtests, 146.308s). Common-code, conversion-record, wait and Windows guards passed; zero actual code warnings.
- Native ThinkPad verification used archive OID 3d097ae79533c15cf0ff9a8a123e96c55ef22ce5 verified by git get-tar-commit-id, CGO_ENABLED=0 and isolated HOME/USERPROFILE/TEMP/TMP with real Go caches. Seven commands passed without skips or code warnings: scenery CacheLimits/HTTPLifecycle/HTTPStuckReaders; rail child propagation; worker overlay lead; remote mail both stale cases; all three config stress tests/both scopes; approval caps; Windows static guards. CacheLimits logged unfinished .part size 1283 bytes. All native temporary files/directories were removed and absence confirmed; lead notified and slot released.
- Evidence: shared parent scratch phase1-windows-evidence.txt, phase1-wsagent-evidence/README.md and retained jobs, phase1-probe-config-evidence.txt, cache-positive-size-evidence.txt; local thinkpad-native.log under /tmp/ws-stabilization-extinct-cut-plow.
- Decisions: compatibility T0, with no wire/store/manifest change. The base already contained cliHello canonicalization; remote_mail_test.go required no edit. Optional Minor coverage gap remains in the pre-existing immediate inside-debounce counter assertion; no product bypass was observed.

### Phase 2: Pre-Existing Browser Test Sync Fixes (S01 & S02)

- `agents-plugin-tool/internal/wsdashboard/testdata/board-popup-composer.browser.cjs:182` (`TestBoardPopupComposerBrowser`, S01): inside the `if (live)` branch, add `await page.locator('.bpc-pop[data-no-voice="0"] .bpc-mic').waitFor({ state: 'visible' });` immediately before `verifyVoiceGeometry(page)` (the standalone pass keeps `data-no-voice="1"` and hides the mic, so an unconditional wait would hang) so async `/api/voice/capabilities` finishes before width measurement.
- `agents-plugin-tool/internal/wsdashboard/testdata/rail-hover.browser.cjs:119-126` (`TestRailHoverUpdatesBrowser`, S02): add `window.dispatchEvent(new Event('blur'));` inside the fake-hide `evaluate` block so `clearWindowFocus` sets `suppressFocusUntilInput` like a real window hide without emitting hidden `visibilitychange` (clears both Mac S02 and hosted Ubuntu browser red).

### Result (3d097ae79533) - 2026-12-28

- Live composer waits for its visible microphone before geometry measurement; standalone mode keeps its hidden microphone contract. Rail fake-hide emits blur to follow the real focus-suppression lifecycle.
- Verification: S01 TestBoardPopupComposerBrowser and S02 TestRailHoverUpdatesBrowser each passed count=5 on wsl-build and Home Mac, zero skips or code warnings. The Mac job used only default headless Chromium through the durable Playwright module, non-exclusive execution and isolated canonical HOME/TMPDIR, preserving real Go caches; no windowed browser or Electron ran. Required generated assets were built remotely and fetched before the Mac run.
- Evidence: phase2-linux-evidence.txt in shared parent scratch and /tmp/ws-stabilization-extinct-cut-plow/mac-browser.log (172.494s). The fixture inputs were unchanged through the final reviewed code head; the browser log itself does not embed a commit ID.

### Phase 3: CI Workflow, Shard Expansion, Module Pre-Download, and Lockstep Contracts/Docs

- **Explicit Go module pre-download & discovery compile headroom:**
  - In `.github/workflows/ws-mcp-ci.yml` (`test` job after `:337-341` and `lite` job after `:467-471`), add a `Download Go modules` step (`timeout-minutes: 5`): `python scripts/ci_retry.py run go-mod-download -- go mod download`. Both jobs already default to `working-directory: agents-plugin-tool`.
  - Set `WS_SHARD_DISCOVERY_TIMEOUT_SEC: "360"` in the `Run tests` env (`ws-mcp-ci.yml:358+`) to cover cold build-cache `go test -list` compilation without colliding with `test_ci_test_shard.py:194`. The script caps it at the time left in the `840s` shard budget, so the `18m` step timeout still holds.
  - Add `go-mod-download` rows for both the `test` and `lite` jobs to the `ci_retry` command table in `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go:2701-2708`. The table does not fail when a row is missing.
- **4-leg Ubuntu `lite` matrix (preserving job id `lite`):**
  - Convert `.github/workflows/ws-mcp-ci.yml:435+` `lite` job to a 4-leg `fail-fast: false` matrix: `{lite: "mcp", args: "mcp"}`, `{lite: "wsagent", args: "wsagent"}`, `{lite: "wsdashboard", args: "wsdashboard"}`, `{lite: "rest", args: "ws-mcp+rest"}`, running `bash scripts/ci-test-shard.sh lite ${{ matrix.args }}` with `WS_SHARD_DEADLINE_SEC=840`.
  - Gate extra `lite` steps (`wsdev`, python contracts, fixtures, race) on `if: matrix.lite == 'rest'` and set artifact name to `ws-mcp-ci-lite-${{ matrix.lite }}`.
  - Keep job id `lite` unchanged so `verdict` and `ws-mcp-release.yml` require zero changes.
  - All four `lite` selectors already work in `ci-test-shard.sh`, and their union equals `lite all`. Optionally add a 4-leg `lite` partition check in the `verify_shards` function, `scripts/ci-test-shard.sh:1378-1399`; its `linux` check already covers the same five package groups.
  - Update `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go:716-717` (name/run strings + assert matrix covers `lite all` exactly once) and `ai-docs/manuals/testing.md:304,505`.
- **Windows shard expansion (`22 -> 28` legs, `WS_SHARD_DEADLINE_SEC=840` unchanged):**
  - Expand Windows matrix (`ws-mcp-ci.yml:144-165`) and `windows_shard` workflow_dispatch options (`:64-85`): `mcp` `6 -> 8`, `wsagent` `5 -> 7`, `ws-mcp` `2 -> 3`, `rest` `3 -> 4` (`wsdashboard` stays `6`).
  - Implement a real **4-way pinned `rest` map** in `agents-plugin-tool/scripts/ci-test-shard.sh:236-302` (balanced across the 4 buckets rather than falling back to 2-way on `count != 3`):
    - bucket 0: `wswhiteboard`, `wsholdergo`, `wsmeta`, `wsext`
    - bucket 1: `wsreview`, `wsrsrc`, `wslock`, `wsremoterelay`, `wstracker`
    - bucket 2: `wsrationalecache`, `wsremote`, `wsauditstore`, `wsdoc`, `wslockhistory`, `holderhub`
    - bucket 3: `wsindex`, `execjob`, `wsgit`, `wsrationale`, `wsi18n`
    - These are the same 20 packages the 3-way map pins. Every other `rest` package keeps the sorted round-robin assignment (`i % 4`).
  - Update all lockstep pins in `scripts/ci-test-shard.sh` (`:43-45`, `:1360-1399` `rest4` verification, `:1401` `mcp:8, cmd/ws-mcp:3, wsagent:7`, `:1428`), `internal/wsrsrc/ci_contract_test.go` (`:109-111` / `:671` fake inventory `>= 8` names in both lanes, plus the round-robin expectations that shift with it at `:313-332`, `:355-371` and `:531-538`; `:288-309` & `:456-475` 4-way rest union/bucket tests; `:620` verify-output strings `rest/3 and legacy rest/2 package partitions` and `wsagent/5`; `:648` matrix list; `:662` options check), `scripts/test_ci_test_shard.py` (`:552-590` verify fixture, which has only 3 `rest` packages and 6 tests, so `rest/4`, `mcp/8` and `wsagent/7` would select nothing; `:588-590` output strings; `:656`, which pins the 2-way fallback for `rest 2 4`), the shard-count comment at `ws-mcp-ci.yml:281-295`, and `ai-docs/manuals/testing.md:293-295`.

### Result (3d097ae79533) - 2026-12-28

- Expanded Windows from 22 to 28 legs (mcp 8, wsagent 7, ws-mcp 3, rest 4, wsdashboard 6), preserving the retained rest/3 and legacy rest/2 maps and adding exact rest/4 pins. Ubuntu lite has four package-family legs under the unchanged lite job ID; extra checks run once on rest and artifacts are unique per leg.
- Added five-minute retried module pre-download to test/lite and 360s discovery headroom only on the matrix test step. Kept 840s shard deadline, 18m step and 25m job caps, retry window and long jobs unchanged. Workflow, dispatch choices, shell/Python/Go contracts and testing manual agree.
- Integrated wsl-build verification passed: full wsrsrc (120 pass, eight skips), full wstestutil (67 pass), JS wait ratchet, 91 Python shard tests, real-module full and lite shard verification (121 packages, 119 default, rest/4 counts 28/29/30/28, zero gaps/duplicates), 36 Werk caller tests and generate-package-assets.py --check. All required static guards passed and no ratchet baseline rows were added. Zero actual code warnings; three warning keyword matches were existing test names.
- The eight wsrsrc skips were six jq-dependent release contracts and two opt-in manifest regeneration checks. Under the explicitly authorized narrow Mac exception, TestCIVerdict, TestCISelectorVerdictReleaseGate and TestCIReleaseLongSkipGate passed locally with /usr/bin/jq (three pass, zero skips, zero warnings, 1.822s). Three unchanged release-script jq tests remain unrun: CIReleaseTargetResolution, CIReleaseCIGateTagSHA and CIReleaseWerkschaftTagPublication. No jq was installed or downloaded on wsl-build.
- Full independent pre-merge review: correctness, fit, test and performance, each fresh read-only large, cleared exact range 6cc1447b1c5e3a9b229c131ba9213f2fe2f3b255..3d097ae79533c15cf0ff9a8a123e96c55ef22ce5 with zero Critical/Important and clean same-daemon receipts. All four artifacts were inspected; none emitted escalation. Optional Minor notes: redundant probe diagnostic required by the plan, manual terminology for retained rest/3, pre-existing debounce assertion coverage, and the earlier commit's evidence attribution clarified in Phase 1 above.
- Known limits: full post-merge GitHub Actions ws-mcp CI (long_tests=false, 28 Windows and four lite legs plus verdict), per-leg start delay/elapsed and any rc=124 cause classification remain Main-owned, explicitly accepted in the lead handoff. No hosted CI green verdict or proof that every leg fits 840s is claimed by this ticket result; Main must capture those timings and diagnose/rebalance within the approved pins if needed.
- Evidence: phase3-ci-evidence.txt in shared parent scratch; /tmp/ws-stabilization-extinct-cut-plow/integration and mac-jq.log; four findings artifacts ending 43c11873, 95833430, da831f70 and 7ca909c3 under the clone review-paths store.
- Dogfood surprise: parent exec.tail cannot read a child's session-scoped exec ID (job not found); children saved retained logs in shared scratch. An early asset-presence report reflected a placeholder; parent generated/fetched actual package and frontend assets before verification. Neither workaround changes shipped behavior. The local-only machine manual was absent from this pooled checkout and read from the primary clone.

## Verification

- **Phase 1:** `go test -race -count=10` on all modified Phase 1 Go tests (`request_approval`, `compaction_hint_pending` and the changed `fleet.start` twins, `pirpc_effort_runner`, `openrouter_probe`, `cron_seams`, `wsconfig` concurrent writes) passes with 0 failures. The `cmd/ws-mcp` tests that call `cliHello` pass once.
- **Phase 1:** Native Windows verification (ThinkPad / Windows runner) of all 5 Windows `TEST_ONLY` fixes + `TestRequestApprovalCapsUndeliveredDenialsPerRequester` + `TestConcurrentAgentsTierAndResolverWritesNoLostWrites` passes. `d.read` reports a nonzero size for a partly written `.part` file there.
- **Phase 2:** Targeted browser tests (`go test -tags browser -run 'TestBoardPopupComposerBrowser|TestRailHoverUpdatesBrowser' ./internal/wsdashboard`) pass with `-count=5` on macOS, where both failures were seen, and on Linux.
- **Phase 3:** CI contract & shard script verification passes: `go test ./internal/wsrsrc/...` (including `ci_contract_test.go`), `go test ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`), `bash scripts/ci-test-shard.sh verify`, and `python -m unittest discover -s scripts -p test_ci_test_shard.py -v`, all from `agents-plugin-tool/`.
- **Phase 3:** Full `ws-mcp CI` workflow run (`long_tests=false`, all Ubuntu `lite` 4 legs + all 28 Windows legs + `verdict`) completes green with zero `rc=124` exits from either cause.
- **Phase 3:** Record each leg's start delay and elapsed time in the Result. For any `rc=124`, name the cause by comparing the shard's elapsed time with `840s` and its end time with `WS_TEST_RETRY_DEADLINE`. The log text `RETRY DEADLINE EXCEEDED` appears for both causes, so it does not identify one.
- **Phase 3:** If a leg still exceeds `840s`, the 4-way `rest` pins may be rebalanced within this ticket. Any other change to `(10019)` (family counts, deadline, retry window) goes back to the owner with the per-leg timings.
