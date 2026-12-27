---
title: "develop GHA CI 크로스 OS 실패 테스트 12건(테스트 11건·Windows walkTicketFiles 1건) 일괄 복구"
related:
  261213-chore-wire-pure-node-dashboard-tests-into-verify: "shares frontend-companion-scenery-lifecycle.test.js (Phase 1 G1); fixing it here unblocks develop CI immediately without touching shared runner, shard, or manual files"
  261116-bug-ws-hosted-lan-change-replacement-test-failure: "older Linux baseline idea ticket for TestHostedConnectionSeeingALANChangeReplacesTheDaemon; repeated Linux verification confirms whether adding session_key clears all failures or exposes an older latent flake"
  261219-bug-core-holder-windows-runtime-and-test-parity: "precedent for Windows os.ReadDir on a regular file aliasing os.ErrNotExist (missingDiscoveryDir)"
  261227-bug-rationale-query-spikes-daemon-heap: "origin of the CorpusCacheUncoveredErrors/readdir_error invariant"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: f211fdff713132ba
sage-review-completeness-reviewed: f211fdff713132ba
promoted: 2026-12-27
completed: 2026-12-27
---

# Repair 12 Legacy Cross-OS CI Failures on `develop` (11 Test-Only + 1 Windows `walkTicketFiles` Divergence)

## Background

Cross-OS pre-release triage of the legacy non-browser matrix failures from cancelled `develop` GHA Run `52084702983` (base `46b74da73c`), combined with static ground-truth audits on current `develop` (`f86e5f1c70`) and native Linux/Windows probe logs, identified **12** persistent failures on `develop` (after separating the single release-blocking Windows fail-closed reason fix in `internal/wsdashboard/card_open_path.go` and two tests already passing on both OSes):

1. **Cross-OS Node/JS contract suites (4 failures — all test/harness drift):**
   - `TestFrontendLoafPhase2Contracts` (`agents-plugin-tool/internal/wsdashboard/frontend_node_suites_test.go:38-44` -> `frontend-loaf-phase2.test.js`, `frontend-loaf-phase2-harness.cjs:12-13,53,144-153`): the fake DOM imported from `wswhiteboard/check_form_test.go` (`formPrelude`, `sel` / `one`) does not support `:scope >` in either selector method (`wswhiteboard/check_form_test.go#L60-L75`), which standard production stream assets (`wswhiteboard/assets/stream.js:39,42`, `stream-events.js:19,179-209`, `stream-panels.js:187,208`) legitimately use.
   - `TestFrontendCompanionSceneryLifecycleContracts` (`agents-plugin-tool/internal/wsdashboard/frontend_node_suites_test.go:112-114` -> `frontend-companion-scenery-lifecycle.test.js:18-24,89`): evaluates split companion scripts individually, whereas production (`pages.go:279-350`, `script_bundles.go:29-42,178`) concatenates them with `""` so multi-file IIFEs introduced by `35ba0ded44` and `c6d48ecd00` share scope. Also tracked inside blocked ticket `261213-chore-wire-pure-node-dashboard-tests-into-verify` (Phase 1 G1).
   - `TestRailRowMenuSquadPromotionScript` (`agents-plugin-tool/internal/wsdashboard/railscript_test.go:1079-1498`, stubs `:1182-1266`, `rpRowMake` `:1304-1306`): commit `60a5df9f1f` added a call to `rpPop` (`assets/dashboard-rail-row-menu.js:33`, defined in `assets/dashboard-rail-popovers.js:45-51`) and stubbed it in `auth_refresh_ui_test.go:483`, omitting `railscript_test.go`.
   - `TestSessionHireClientContracts` (`agents-plugin-tool/internal/wsdashboard/session_hire_client_test.go:10-12` -> `frontend-session-hire.test.js:567-611`, assertions `:582,:600`): commit `60a5df9f1f` (Owner `(9714)=ok`) removed native `b.title` tooltips across row menus, added `aria-label`, and moved `reason || desc` into `.d-hire-mi-why` (`hidden = !disabled`) wired via `aria-describedby` (`assets/dashboard-session-hire.js:659-701`).

2. **Two failures observed on Linux and one timing race (3 test-only failures):**
   - `TestHostedConnectionSeeingALANChangeReplacesTheDaemon` (`agents-plugin-tool/cmd/ws-mcp/daemon_proxy_heavy_test.go:164-368`, `setHostedDashboardLAN` `:351-368`): calls `config.tune` for global-only `dashboard.lan_enabled` without `session_key`, failing after commit `89fb2a4f24` intentionally required a lead `session_key` (`internal/mcp/config_manifest.go:469`, `server_dispatch_config.go:100-103`, `server_sessions.go:346-351`). The lead check applies across OSes. Only the watch test below requires Linux. Older baseline note: `261116-bug-ws-hosted-lan-change-replacement-test-failure`.
   - `TestRAMSnapshotLinuxNativeWatchBudget` (`agents-plugin-tool/internal/wsconfig/ram_snapshot_test.go:491-531`, assertion `:523`): still expects `len(snapshots.dirs) == snapshotLimit` (256) after commit `66eaac2ed5` (decision `(8501)`) intentionally capped native watched directories at `watchedDirLimit = 64` (`internal/wsconfig/ram_snapshot.go:22-30,184-194,236-281`, as this cap supersedes the directory bound in `f23f476ef1` while keeping the 256-file limit).
   - `TestTenantConnectionSubscriptionsReleaseOnDetachAndExpiry` (`agents-plugin-tool/internal/wsholdergo/tenant_connection_writer_test.go:11-56`, assertion `:48-53`): failed in GHA `lite` with retained quota. That lane does not run this package under `-race` (`.github/workflows/ws-mcp-ci.yml#L511-L513`). `tenantTestStatus` (`:42`) uses `f.c`. The client can see the reply before the writer completes its callback and releases bytes (`server_transport.go#L238-L246`, `server_transport.go#L540-L568`). Calls and pending counts drop only after both dispatch and reply complete (`tenant_connections.go#L160-L191`). Because `owner.Done()` (`server.go:317-320`) does not wait for pending tenant calls, the one-shot assertion at `:48-53` races against `f.c`'s release. Static audit found all checked fields synchronized under `f.s.mu`.

3. **Windows-only failures (4 test-only + 1 low-severity Windows production divergence + 1 latent sibling bug):**
   - `TestCurlResponseRollbackAndRevocation/parent-swap` (`agents-plugin-tool/internal/wsdashboard/curl_response_test.go:136-204`, case `:161-167`) and `TestStreamRollback/parent` (`agents-plugin-tool/internal/wsfs/stream_test.go:48-103`, case `:68-71`): the fault-injection hook invokes `os.Rename` on the parent directory while the staging and target files are open inside it (`wsfs/file_intent.go:355-459`, `mutation_staging_sibling.go:7-9`). Windows refuses to rename a directory holding open children even with `FILE_SHARE_DELETE` (`wsfs/file_intent_windows.go:178`), making the test swap impossible on Windows.
   - `TestCodexLeadSyntheticCreateControlsAndResume` (`agents-plugin-tool/internal/wsagent/codex_lead_test.go:404-549`, fixture `:411`, assertion `:433-434`): passes `CODEX_HOME=/synthetic/account`, which lacks a Windows volume so `!filepath.IsAbs(home)` (`codex_shard.go:113`) legitimately falls back to injecting `WS_MCP_SESSION_TOKEN` (verified on Windows at `:434`).
   - `TestOwnerGrantRefusesASymlinkRetargetedAfterTheCard` (`agents-plugin-tool/internal/wsagent/owner_grant_test.go:475-507`, assertion `:490-492`) and its latent sibling `TestOwnerGrantConcurrentApprovalsWriteNoDuplicate` (`owner_grant_test.go:528,539`): compare raw Windows backslash paths with `strings.Contains` against JSON-marshaled `card.Input` (`owner_grant_approval.go:104`), where backslashes are escaped as `\\`.
   - `TestCorpusCacheUncoveredErrors/readdir_error` (`agents-plugin-tool/internal/wsrationale/corpus_digest_test.go:425-441`, guard `:434-436`; production `agents-plugin-tool/internal/wsrationale/corpus_digest.go:162-201`, `:171-176`): verified on Windows at `:435` (`fixture ReadDir err open ...\ai-docs\tickets\ready: The system cannot find the path specified.; want an error other than not-exist`). On Windows, `os.ReadDir` on a regular file returns `ERROR_PATH_NOT_FOUND`, which matches `os.ErrNotExist` (exact precedent in `261219-bug-core-holder-windows-runtime-and-test-parity` / `internal/wsholdergo/discovery.go:246-268` `missingDiscoveryDir`). Consequently, `walkTicketFiles` silently skips a regular file occupying a ticket status directory path instead of returning an error, allowing `Query` to cache it and violating the `261227-bug-rationale-query-spikes-daemon-heap` invariant. Severity is low (pathological layout only), so it stays off `release/0.57.0` and lands here on `develop`.

Under Owner decision `(9808)=a`, `release/0.57.0` stays frozen (taking only the single `card_open_path.go` product fix) while these 12 items are resolved cleanly on `develop` (`0.57.1`) without touching shard scripts, CI contracts, or testing manuals.

## Decisions

- **(9809)=ok [announced] — Standalone `develop`-only `bug` ticket (`T0 transparent`), conflict-free with `release/0.57.0` and parked CI tickets (Owner-confirmed):**
  - Track all 12 items under standalone `bug` ticket `261227-bug-develop-ci-cross-os-test-hygiene` targeting `develop` (`0.57.1`, `T0 transparent`) with zero edits to `release/0.57.0`, `scripts/ci-test-shard.sh`, `internal/wsrsrc/ci_contract_test.go`, `frontend/test-node-suites.mjs`, or `ai-docs/manuals/testing.md`.
  - Follows Owner `(9808)=a` (splitting the 11+1 legacy CI failures off `release/0.57.0`), uses `bug` category due to the confirmed Windows `walkTicketFiles` production divergence, and avoids merge conflicts with parked `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` and blocked `261213-chore-wire-pure-node-dashboard-tests-into-verify`.
- **(9810)=ok [technical] — In-place repairs for the 4 cross-OS Node/JS contract suites (Owner-confirmed):**
  - Support `:scope` locally in `frontend-loaf-phase2-harness.cjs` (matching `testdata/board-dial-and-preview.test.cjs`), concatenate `bundleFiles().map(assets).join('')` in `frontend-companion-scenery-lifecycle.test.js` matching `script_bundles.go`, stub `rpPop` in `railscript_test.go` matching `auth_refresh_ui_test.go`, and update `frontend-session-hire.test.js` (`:582,:600`) to assert `aria-describedby` + `.d-hire-mi-why` text matching `60a5df9f1f` (Owner `(9714)=ok`, leaving enabled-state `js.hire.root.desc` in the hidden `.d-hire-mi-why` span for assistive tech rather than a native hover tooltip).
  - **Rejected:** Mutating shared `wswhiteboard/check_form_test.go` `formPrelude` (wider blast radius); deferring `frontend-companion-scenery-lifecycle.test.js` to blocked `261213` (leaves `develop` CI red); restoring removed native `b.title` tooltips on the session-hire menu.
- **(9811)=ok [technical] — Production-preserving repairs for the 2 Linux Go tests and 1 timing race (Owner-confirmed):**
  - Authenticate `before`/`after` via `.login(h.project)` and pass `session_key` in `setHostedDashboardLAN` (`cmd/ws-mcp/daemon_proxy_heavy_test.go`) with repeated Linux checks against any residual baseline issue from `261116-bug-ws-hosted-lan-change-replacement-test-failure`; update `TestRAMSnapshotLinuxNativeWatchBudget` (`internal/wsconfig/ram_snapshot_test.go`) to expect `watchedDirLimit` (64) and assert `starts - stops == watchedDirLimit` before `CloseWatchers` while keeping its Linux guard; replace the one-shot post-`tenantTestStatus` check (`internal/wsholdergo/tenant_connection_writer_test.go`) with `wstestutil.Wait` under `f.s.mu`, gated on `-race -count=50` confirming zero real data races (fixing production synchronization instead if `-race` reveals one).
  - **Rejected:** Relaxing `config_manifest.go` global-only lead authority (`89fb2a4f24`); raising or altering `watchedDirLimit=64` (`66eaac2ed5` / `(8501)`); adding raw sleeps or rewriting `maybeCloseLocked`.
- **(9812)=ok [technical] — Targeted Windows repairs, latent sibling fix, and real `walkTicketFiles` Windows fix (Owner-confirmed):**
  - Skip only `parent-swap` (`curl_response_test.go`) and `parent` (`wsfs/stream_test.go`) on `runtime.GOOS == "windows"` with explicit reason; replace `"/synthetic/account"` with `filepath.Join(t.TempDir(), "account")` in `codex_lead_test.go`; compare against `json.Marshal(path)` in both `TestOwnerGrantRefusesASymlinkRetargetedAfterTheCard` and sibling `TestOwnerGrantConcurrentApprovalsWriteNoDuplicate` (`owner_grant_test.go`); fix `wsrationale/corpus_digest.go` (`walkTicketFiles` `os.ErrNotExist` branch) by statting `dir` and ancestors up to `root` (mirroring `internal/wsholdergo/discovery.go` `missingDiscoveryDir`) and returning `err` when an existing component is not a directory, plus replacing `corpus_digest_test.go`'s `!os.IsNotExist` guard with an `os.Stat` fixture check.
  - **Rejected:** Disabling whole rollback tests on Windows; weakening `!filepath.IsAbs(home)`; raw unescaped path substring assertions on JSON payloads; skipping `TestCorpusCacheUncoveredErrors/readdir_error` on Windows and hiding the `walkTicketFiles` invariant divergence.
- **(9813)=a [policy] — Promote immediately to `ready/` and execute on `develop` in parallel with `v0.57.0` (Owner-confirmed):**
  - Promote via `ticket-handler` fact population and Sage review now so implementation runs on `develop` in parallel with `v0.57.0` CI/canary acceptance without blocking release work.
  - **Rejected:** Option B — parking in `todo/` until after `v0.57.0` ships.

- **(9814) [technical, auto-confirmed]** Use the explicit native Windows test selections in Phase 1 with verbose output to distinguish both authorized skips from missing coverage. Equivalent Windows CI shard results remain valid.
  - **Rejected:** Inferring execution from cross-compilation or an unqualified package pass.
- **(9815) [announced, auto-confirmed]** Under (9809)–(9812) and the no-weakening constraint, repair secondary harness drift within the listed tests. If another product defect surfaces outside the authorized repairs, report the failing assertion to the lead before changing production code.
- **(9816) [announced, auto-confirmed]** Apply (9810) to each comma-separated selector in the local harness. `wswhiteboard/assets/stream-panels.js#L208` uses `:scope >` twice in one call.
- **(9817) [technical, auto-confirmed]** Verify genuine absence with the existing `TestBulletExtraction` and `TestCorpusCacheRereadMismatchNotStored` fixtures alongside `readdir_error`. These cover a missing ticket tree and missing sibling status directories, respectively.
  - **Rejected:** Duplicating those fixtures in a new test.
- **(9818) [announced, auto-confirmed]** Under (9811) and (9815), a residual LAN product failure requires a report to the lead. The synchronization repair exception applies only to a confirmed tenant data race.

## Constraints

- **Branch & release isolation:** Target `develop` (`0.57.1`) only. Make zero edits to `release/0.57.0`.
- **Zero conflict with parked CI/runner tickets:** Do not modify `agents-plugin-tool/scripts/ci-test-shard.sh`, `agents-plugin-tool/internal/wsrsrc/ci_contract_test.go`, `agents-plugin-tool/frontend/test-node-suites.mjs`, or `ai-docs/manuals/testing.md` so this ticket does not collide with `261226-feat-browser-playwright-sweep-lane-and-skip-visibility` or `261213-chore-wire-pure-node-dashboard-tests-into-verify`.
- **Testing & ratchet compliance:** Follow `ai-docs/manuals/testing.md` strictly — zero new `TestTestwaitRatchet` baseline rows, zero raw `time.Sleep`/`time.After`/timers, zero `TestWindowsTestStaticGuards` violations, zero verbatim prose-pin tests, and no hardcoded machine-local `exec.lock_profiles` names.
- **No assertion weakening:** Never mask a real product defect or race behind a skip or weakened assertion. Apply (9815) to secondary failures. If repeated Linux runs of `TestHostedConnectionSeeingALANChangeReplacesTheDaemon` expose a residual product defect, stop and report the failing assertion to the lead. If `-race -count=50` on `TestTenantConnectionSubscriptionsReleaseOnDetachAndExpiry` confirms a data race, fix the underlying synchronization under (9811) and rerun the race check.
- **Compatibility: T0 transparent** against `v0.56.2` — 11 test fixes plus 1 internal Windows error-classification fix in `wsrationale` `walkTicketFiles` for pathological file-at-status-dir layouts; no MCP tool/schema, wire protocol, or persistent store change.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 7f26fe5203 (2026-12-27, commit): "Streaming walkTicketFiles/digestTicketFiles reuses one []byte buffer so pre-slot validation retains zero raw ticket bytes in heap." — bearing: constrains
- f2f663c0ee (2026-12-27, commit): "The unresolved-home case must clear the daemon's own HOME/USERPROFILE: codexShardEnv falls back to it when the launch environment has none." — bearing: supports
- deb5e148db (2026-12-18, commit): "Use real authenticated Core/net.Pipe connections and shared Service.mu admission seams to establish quota boundaries independently of scheduler speed." — bearing: supports
- a05a081163 (2026-12-18, commit): "Assignment: test-only migration for ticket 261217 unified session controls panel, preserving composer/whiteboard and hire coverage without production changes." — bearing: supports
- f23f476ef1 (2026-12-12, commit): "Remove the 32-directory config cap because subscriptions now consume watch descriptors in one instance, bounded by the 256-entry snapshot cache." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names 12 existing test or harness files and `internal/wsrationale/corpus_digest.go` under `agents-plugin-tool/`. |
| scope.surface | cross-module | `cmd/ws-mcp`, `internal/wsdashboard`, `wsconfig`, `wsholdergo`, `wsfs`, `wsagent` and `wsrationale` participate. |
| scope.new_public_symbol | no | (9812) changes the unexported `walkTicketFiles` error branch. `Query` keeps its signature. |
| scope.new_type_contract | no | (9809) and (9812) retain the MCP schemas, stored data and existing error return types. |
| scope.test_surface | existing | Phase 1 updates existing Go and Node suites, including `owner_grant_test.go#L475-L555` and `corpus_digest_test.go#L425-L441`. |
| complexity.reuse_points | confirmed | `daemon_proxy_test.go#L205-L219` login, `tenant_connection_writer_test.go#L20-L26` locked Wait predicate, `discovery.go#L246-L268` missing-directory precedent, `auth_refresh_ui_test.go#L483` rpPop stub. |
| complexity.side_effect_risk | moderate | The walk serves digest validation and ticket reads in `wsrationale/corpus_digest.go#L205-L217` and `wsrationale/tickets.go#L75-L86` and `wsrationale/tickets.go#L370-L378`. Classification affects all three paths. |
| risk.correctness | moderate | An absent directory and a file occupying it can both yield ErrNotExist on Windows. The latter must fail without caching a partial result (`corpus_digest_test.go#L425-L441`). |
| risk.fit | moderate | The scenery fixture overlaps 261213-chore-wire-pure-node-dashboard-tests-into-verify Phase 1 G1. (9809) excludes changes to the shared runner. |
| risk.test | high | The watch test skips off Linux, the LAN test needs the heavy tag, the Node wrappers need the browser tag, and the rollback hooks differ on Windows. Tenant cleanup depends on dispatch and reply order. |
| risk.security_or_contract | moderate | LAN tuning requires a lead session (`server_sessions.go#L346-L357`). Synthetic token transport and approval-card directory identity remain asserted under (9812). |

## Phases

### Phase 1: Repair All 12 Cross-OS Failures (11 Test-Only + 1 Windows `walkTicketFiles` Fix) and Latent `owner_grant_test.go` Sibling

Implement the confirmed repairs `(9809)`–`(9812)` across all three failure groups on `develop`:

1. **Cross-OS Node/JS contract suites (`internal/wsdashboard`, `(9810)`):**
   - `frontend-loaf-phase2-harness.cjs`: handle `:scope >` at the start of each comma-separated alternative locally for both `querySelector` and `querySelectorAll` (see `testdata/board-dial-and-preview.test.cjs#L142-L150` and the current `querySelectorAll` override at `frontend-loaf-phase2-harness.cjs#L147-L150`) so `TestFrontendLoafPhase2Contracts` runs all contract groups cleanly; fix any secondary harness drift exposed behind the `:scope` throw without weakening live assertions.
   - `frontend-companion-scenery-lifecycle.test.js`: evaluate `bundleFiles()` concatenated with `""` in a single `vm.runInContext` call matching `script_bundles.go`.
   - `railscript_test.go`: stub `rpPop` in `TestRailRowMenuSquadPromotionScript` matching `auth_refresh_ui_test.go` and verify all subsequent assertions in the test pass.
   - `frontend-session-hire.test.js`: update `TestSessionHireClientContracts` to check that `aria-describedby` matches the `.d-hire-mi-why` element id in both states. Preserve the visible reason key when disabled and assert the hidden `js.hire.root.desc` when enabled (`assets/dashboard-session-hire.js#L678-L691`).
2. **Linux Go tests + timing race (`cmd/ws-mcp`, `internal/wsconfig`, `internal/wsholdergo`, `(9811)`):**
   - `daemon_proxy_heavy_test.go`: update `TestHostedConnectionSeeingALANChangeReplacesTheDaemon` and `setHostedDashboardLAN` to use `.login(h.project)` in place of each standalone initialize (`:197`, `:289`). It already initializes and returns a lead key (`daemon_proxy_test.go#L205-L219`). Pass the corresponding `session_key` for each toggle (`:212`, `:322`). Preserve the successor initialization and drained stream checks (`:271-275`, `:288-292`).
   - `ram_snapshot_test.go`: update `TestRAMSnapshotLinuxNativeWatchBudget` comment and expected watched-dir count (`:520-523`) from `snapshotLimit` to `watchedDirLimit` (64) and assert `starts - stops == watchedDirLimit` before `CloseWatchers`, keeping its Linux guard.
   - `tenant_connection_writer_test.go`: update `TestTenantConnectionSubscriptionsReleaseOnDetachAndExpiry` to wait for `f.c` release via `wstestutil.Wait`. Keep all five expiry checks (`:48-53`), locking `f.s.mu` inside each predicate call as at `:20-26`.
3. **Windows Go tests + `wsrationale` production fix (`internal/wsdashboard`, `internal/wsfs`, `internal/wsagent`, `internal/wsrationale`, `(9812)`):**
   - `curl_response_test.go` (`TestCurlResponseRollbackAndRevocation/parent-swap`) and `stream_test.go` (`TestStreamRollback/parent`): skip only the impossible directory-rename subtest on `runtime.GOOS == "windows"` with an explicit reason while keeping sibling subtests active on Windows.
   - `codex_lead_test.go` (`TestCodexLeadSyntheticCreateControlsAndResume`): use the same `filepath.Join(t.TempDir(), "account")` value for the `CODEX_HOME` fixture (`:411`) and assertion (`:433`). Verify later assertions on Windows.
   - `owner_grant_test.go` (`TestOwnerGrantRefusesASymlinkRetargetedAfterTheCard` and sibling `TestOwnerGrantConcurrentApprovalsWriteNoDuplicate`): compare against `json.Marshal(path)` rather than raw backslash paths.
   - `wsrationale/corpus_digest.go` (`walkTicketFiles`) and `corpus_digest_test.go` (`TestCorpusCacheUncoveredErrors/readdir_error`): in `walkTicketFiles`'s `os.ErrNotExist` branch, adapt `missingDiscoveryDir` (`internal/wsholdergo/discovery.go#L246-L268`) to stop at the repository `root`. Skip genuine absence and return the read error for an existing non-directory component. In the test, replace the fixture guard `err == nil || errors.Is(err, os.ErrNotExist)` (`corpus_digest_test.go#L434-L436`) with an `os.Stat` check for an existing non-directory. Keep the empty-result, error and no-cache checks at `:437-440`.

Verification:

Run from `agents-plugin-tool/` with `WS_MCP_NAMESPACE` unset. Use the isolated environment described in `ai-docs/manuals/testing.md`.

- Build frontend assets (`node frontend/build.mjs --install`) and run all 4 cross-OS Node/JS Go wrappers with `go test -tags browser -v -count=1 -run '^(TestFrontendLoafPhase2Contracts|TestFrontendCompanionSceneryLifecycleContracts|TestRailRowMenuSquadPromotionScript|TestSessionHireClientContracts)$' ./internal/wsdashboard` and confirm all four ran without skips (`internal/wsdashboard/board_snap_deck_test.go#L11-L25`). Also run `npm run --prefix frontend verify`. Its Node allowlist does not select these four suites (`frontend/test-node-suites.mjs`).
- Run `env -u WS_MCP_NAMESPACE go test -count=1 -short ./internal/wstestutil` (and with `CI=1`) to confirm zero `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` regressions.
- Run targeted `-race` verification on the timing-race fix: `env -u WS_MCP_NAMESPACE GOMAXPROCS=2 go test -race -count=50 -run '^TestTenantConnectionSubscriptionsReleaseOnDetachAndExpiry$' ./internal/wsholdergo`.
- Run on Linux using a native runner or a Linux profile listed by `ws/config.get(key: "exec.lock_profiles")`. The hosted fixture needs Git and the sibling `agents-plugin-wsflow/rsrc/` tree (`cmd/ws-mcp/daemon_proxy_test.go#L42-L86`).
  - `go test -tags heavy -count=3 -run '^TestHostedConnectionSeeingALANChangeReplacesTheDaemon$' ./cmd/ws-mcp`
  - `go test -count=1 -run '^TestRAMSnapshotLinuxNativeWatchBudget$' ./internal/wsconfig`
- Run `GOOS=windows go vet ./...` locally. On native Windows run the commands below, or verify the same selections in Windows CI. Only `parent-swap` in the curl suite and `parent` in the stream suite may skip under (9812). Confirm that both owner grant tests and the corpus checks actually run.

  ```powershell
  go test -v -count=1 -run '^TestCurlResponseRollbackAndRevocation$' ./internal/wsdashboard
  go test -v -count=1 -run '^TestStreamRollback$' ./internal/wsfs
  go test -v -count=1 -run '^(TestCodexLeadSyntheticCreateControlsAndResume|TestOwnerGrantRefusesASymlinkRetargetedAfterTheCard|TestOwnerGrantConcurrentApprovalsWriteNoDuplicate)$' ./internal/wsagent
  go test -v -count=1 -run '^TestCorpusCacheUncoveredErrors$/^readdir_error$' ./internal/wsrationale
  go test -v -count=1 -run '^(TestBulletExtraction|TestCorpusCacheRereadMismatchNotStored)$' ./internal/wsrationale
  ```

  For (9817), `internal/wsrationale/rationale_test.go#L122-L138` queries a repository containing only `a.txt`. `internal/wsrationale/corpus_cache_test.go#L916-L940` digests and rereads a tree containing only the `ready` status directory. Both must still succeed.

### Result (cd04829472) - 2026-12-27

Completed the 12 repairs and the concurrent owner-grant sibling on `develop`'s implementation branch for 0.57.1 (T0). The only production edit was in `walkTicketFiles`. After a missing-path error it now checks ancestors through the repository root, returning an error for a file occupying a directory. The regression checks an empty result and no cache activity for files at both `ready` and `ai-docs/tickets`. Genuine absence still succeeds.

- `40d3fa683d` authenticated both LAN toggles and moved the explicit initialize-result check into `hostedConn.login`. The watcher test counts live subscriptions against `watchedDirLimit`. The tenant test waits for all five counts to reach zero together under the service lock.
- `39ddd5a24b` fixed per-alternative scoped child selectors, companion bundle evaluation, the rail popover fixture and session-hire accessible descriptions.
- `0f3cadbd83` fixed the absolute Codex home and JSON path comparisons in both owner-grant tests. Only the two open-parent rename injections skip on Windows.
- `cd04829472` fixed ticket directory classification and covered the ancestor case. Release, shard, runner, CI contract and testing manual files stayed unchanged.

**Verification**

- macOS passed the frontend build (106 bundles, two existing size notices), generated package asset parity, and `npm run --prefix frontend verify` including the JS wait ratchet (six broader suite skips). All four previously failing browser-tagged Node wrappers passed without skips, including 54 LoAF, 9 scenery and 20 hire cases plus the rail script.
- Both local and CI-mode short `wstestutil` runs passed the wait ratchet and Windows static guards with no baseline edits. Both `wsagent` static guards passed. Darwin passed the five Windows selections and all 167 short rationale tests. Darwin and Windows `go vet ./...` passed. All seven affected packages cross-compiled for Windows with `heavy,browser` tags.
- Linux and macOS each passed 50 tenant expiry runs under `-race` with two Go processors. Linux passed the watch budget, three heavy LAN replacements with zero leaked direct children, and all three targeted rationale checks on the integrated candidate. No residual LAN failure surfaced.
- Native Windows amd64 verified the archive commit `cd0482947291d1678028a364ff6054343371b4f4` and passed all five verbose selections. Curl passed seven modes and skipped only `parent-swap`. Stream passed four and skipped only `parent`. Codex, both owner-grant tests, the read-error test and both absence fixtures ran and passed. Cleanup found zero stray processes and no test directory, archive or script.
- Full independent correctness, fit, test and performance review cleared `c543c5d6d5..cd04829472` in round one. Two optional fit suggestions remain for reusing the JSON helper and extracting the ancestor loop.
