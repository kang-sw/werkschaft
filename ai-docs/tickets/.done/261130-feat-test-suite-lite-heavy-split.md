---
title: "테스트 스위트 lite/heavy 단계적 분리 (testing.Short + ci-test-shard + 선택적 heavy 빌드 태그)"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c01c36dcdec9352d
sage-review-completeness-reviewed: c01c36dcdec9352d
completed: 2026-11-30
---

# Staged lite/heavy test suite split

## Background

Routine verification currently mixes pure unit tests with binary builds,
daemon processes, Node/browser harnesses, and long coordination waits. A small
Go change or prompt edit should not force the reported roughly 400-second
cmd/ws-mcp or 22-minute wsdashboard full race sweeps. Those timings are owner
survey context, not measurements reproduced during ticket authoring.

The intended outcome is a seconds-scale short test lane for routine feedback,
with targeted race checks and retained full integration coverage in CI and
release verification. The staged approach first establishes runtime skip
boundaries, then removes selected standalone heavy suites from default builds.

## Decisions

- Confirmed owner decision `(1859)=a`: staged hybrid split. Phase 1 adds
  `testing.Short()` guards, explicit script lite/full modes, and verification
  guidance. Phase 2 selectively adds `//go:build heavy` and CI coverage.
- Lite means `-short`: pure unit tests and fast in-memory httptest and
  serialization tests remain active. Heavy fixtures and heavyweight entries
  skip before building binaries, spawning processes, launching Node/browser
  harnesses, or entering long sleeps/timeouts.
- Routine worker/PR verification uses lite plus targeted `-race` on touched
  packages/tests. CI and release gates retain full all/heavy coverage.
  Prefer package race coverage in CI's fast lane where practical.
- Preserve package and top-level test-index sharding, batching for Windows
  command-line limits, and the script's existing 30-minute test timeout.
- Selective build-tag isolation follows Phase 1; do not bulk rewrite the
  module's 1,724 test files. Mixed unit/integration files require extracting
  heavy entries rather than hiding their fast tests behind a tag.
- Compatibility Tier: **T0**. Scope is tests, CI, verification scripts, and
  manuals only; shipped binary behavior, MCP tools/arguments, wire protocols,
  and persisted stores have zero compatibility impact. No runtime read/write
  shape or recovery path changes are authorized.
- Script shape: `lite` is a prefix composing with every existing selector;
  bare selectors remain full and, in Phase 2, inject `-tags=heavy` so
  existing CI and release callers need no edits. Rejected: a standalone
  `heavy` mode or caller-supplied `-tags=heavy`, which would silently drop
  tagged suites from unchanged callers such as release pre-flight.
- CI topology: the existing matrix stays the full/heavy lane; lite runs as a
  separate always-run job so the release gate's two allowed long-job skips
  stay unchanged. Rejected: folding lite into each matrix shard, which
  doubles shard wall time and couples lite to `windows_shard` filtering.
- Browser-harness execution proof runs on w5090; CI keeps its current
  Playwright posture. Rejected: provisioning Playwright in CI, which adds CI
  cost and changes the recorded posture (d5a9797e) without owner approval.
- Confirmed owner decision `(1863)=a`: lite acceptance bar is absolute. On
  w5090 with a warm compile cache, `lite` runs of cmd/ws-mcp and
  internal/wsdashboard each complete within 60 seconds. Module-wide
  `lite all` elapsed time and residual entries above a few seconds are
  recorded in the Phase 1 Result (non-blocking; they feed Phase 2's
  candidate list). Rejected: a relative bound (10% of full wall time) and
  no hard bar.

## Constraints

- Read `ai-docs/manuals/shipped-surface-boundary.md` for agents-plugin-tool
  changes; repository-specific remote testing rules stay in this project's
  guidance rather than leaking into downstream shipped playbooks.
- Read `ai-docs/manuals/ws-mcp.md` for internal/mcp edits and update its
  verification guidance consistently with the script and CI lanes.
- Read `ai-docs/manuals/release-compatibility.md` for internal test changes;
  keep the T0 boundary above.
- Read `ai-docs/manuals/performance.md` for tooling changes. Count avoided
  build/process/file work when evaluating lite; add no runtime persistence.
  The ticket, scripts, and guidance are Type 5 Git-tracked files.
- If verification guidance changes skills, agents, prompts, or conventions,
  read `ai-docs/manuals/skill-authoring.md`; for shared plugin guidance also
  follow `ai-docs/manuals/wsflow-mirroring.md` and its mirroring requirements.
  No frontend asset or production settings changes are needed for this split.
- Remote testing note `no-local-go-test-v3-20261116` (clone layer, updated
  2026-11-27): routine Go tests run on `w5090` because local fake codex.exe
  trips V3. Release/ship Pre-flight and Windows-CI verification alone permit
  local Go tests via `D:/sys_lock.sh run`. Relay this rule to implementers.
  See also `ai-docs/ship/ws.md:149-155`. No local Go tests during authoring.
- Preserve existing OS constraints when adding heavy tags, combining them
  with `heavy` rather than replacing them. Keep shared helpers available in
  each build configuration that references them.
- `all` currently excludes the explicit long group. Preserve that existing
  selection contract and owner-controlled long-job/release posture; heavy
  tagging must not become a new reason to omit a suite that ran previously.
  Full module coverage still includes the separately selected long group.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)

## Verified Evidence

Coordinates below were checked in this checkout; use symbol searches to find
edit sites again as implementation moves code.

- Script location is `agents-plugin-tool/scripts/ci-test-shard.sh`, not root
  `scripts/ci-test-shard.sh`. Line 37 declares wsledger/wstrackerhost as
  long (`long_pkgs=(./internal/wsledger ./internal/wstrackerhost)`);
  54-73 pin rest buckets; 169-172 already include `short` among boolean
  test flags. Lines 271-349 check coverage, and 352-397 dispatch modes.
  Search `select_pkg_test_names`, `run_test_batches`, and `verify_shards`:
  discovery currently uses untagged `go test -list`, so tagged execution must
  also update discovery and partition verification.
- `agents-plugin-tool/cmd/ws-mcp/dashboard_test.go:99-118` builds real
  binaries; `mailbox_test.go:18-26` does likewise. `main_test.go:155`,
  `:205`, and subsequent build entries repeat the pattern.
  `meta_cutover_integration_test.go:50-113` builds pinned old/current
  binaries and starts git archive at line 113. These are Phase 2 candidates,
  alongside dedicated daemon/process E2E files such as daemon_start_test.go
  and daemon_proxy_test.go.
- Plain Node harnesses also need Phase 1 treatment:
  `internal/wsdashboard/agents_island_test.go:17` and
  `internal/wsdashboard/capsules_test.go:14,26` under agents-plugin-tool.
  Search `WS_PLAYWRIGHT_MODULE`, `exec.Command`, `time.Sleep`, and
  `context.WithTimeout` across wsdashboard, wswhiteboard, wsagent, mcp,
  and cmd/ws-mcp to classify heavy work; a timeout's mere presence is not
  sufficient to classify a fast in-memory test as heavy.
- The checkout contains 1,724 `*_test.go` files under agents-plugin-tool.
  Search found no `testing.Short()` calls; existing test build constraints
  are OS/platform constraints, with no heavy lane.
- `.github/workflows/ws-mcp-ci.yml:149-171` prepares Node/frontend/embedded
  packages and invokes matrix shards; lines 247-337 define separate long
  jobs. Keep required harness prerequisites in the lane that executes them.
- `ai-docs/manuals/ws-mcp.md:2626-2644` describes all/long CI and release
  coverage; `:2788-2795` gives Level 1 commands. Update both descriptions
  so routine checks and full release coverage cannot diverge.

## Prior Decisions

- aafb7cbe (2026-11-15, commit): "Keep membership in one Bash array, shared by exclusion and long selection; replace mapfile with Bash 3.2-compatible loops because project ship runs the same selector on macOS." — bearing: constrains
- aafb7cbe (2026-11-15, commit): "Use two explicitly named OS jobs instead of a conditional matrix so skipped names are stable before matrix expansion." Release gate allows skips only for the two long job names — bearing: constrains
- edbdfa7c (2026-11-25, commit): "Added ci-test-shard.sh verify mode proving 100% coverage of all 52 module packages ... and mcp/4 + wsdashboard/2 top-level tests with zero gaps and zero duplicates" — bearing: constrains
- edbdfa7c (2026-11-25, commit): "preserved all/long/rest backward compatibility and macOS /bin/bash 3.2 compatibility (no associative arrays or mapfile ...)" — bearing: constrains
- 32ddba94 (2026-11-29, commit): "Shard batching chosen over shrinking shards: structurally bounded regardless of test count; contract test exercises batch split with CI_TEST_SHARD_MAX_RUN_BYTES=20." — bearing: constrains
- 09dc6a7b (2026-11-27, commit): "Kept .github/workflows/ws-mcp-ci.yml triggered only on pull_request and workflow_dispatch (no develop push trigger); added workflow_dispatch windows_shard choice input" — bearing: constrains
- d5a9797e (2026-11-16, commit): "all/rest select internal/wsdashboard but do not use -short; neither workflow nor shard script provisions Playwright or sets WS_PLAYWRIGHT_MODULE ... browser execution is inferred skipped" — bearing: constrains
- 5d031f05 (2026-11-30, commit): "Use testing.Short guards before selective heavy build tags to establish fast routine checks while retaining integration coverage." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/scripts/ci-test-shard.sh, .github/workflows/ws-mcp-ci.yml, agents-plugin-tool/cmd/ws-mcp/*_test.go, agents-plugin-tool/internal/wsdashboard/*_test.go, ai-docs/manuals/ws-mcp.md |
| scope.surface | internal | tests, CI, scripts and manuals only; Decisions fix Compatibility Tier T0 with no shipped binary, MCP or wire change |
| scope.new_public_symbol | no | none |
| scope.new_type_contract | no | none; test guards and script modes only |
| scope.test_surface | new-files | existing: agents-plugin-tool/internal/wsrsrc/ci_contract_test.go TestCITestShardSelection; Phase 2 extracts heavy tests from mixed files into new heavy-tagged files |
| complexity.reuse_points | confirmed | existing shard script functions select_pkg_test_names, run_test_batches, verify_shards and the short entry in test_bool_flags (ci-test-shard.sh:171) |
| complexity.side_effect_risk | high | a skip guard or build tag wrongly applied silently drops previously running coverage; discovery uses untagged go test -list (ci-test-shard.sh:143) |
| risk.correctness | high | tagged discovery, shard selection, batching and verify partitions must all learn the tag or tests go unscheduled |
| risk.fit | moderate | extends existing shard script and workflow; mixed unit/integration files need careful extraction, 1,724 test files in scope |
| risk.test | high | no local go test allowed; skip-guard correctness and zero-gap partition need w5090 and Windows CI runs, and CI does not set WS_PLAYWRIGHT_MODULE so browser tests may be skipped already |
| risk.security_or_contract | moderate | T0 runtime contract, but release gate allows only the two named long job skips (TestCIReleaseLongSkipGate), so workflow job changes risk breaking it |

## Phases

### Phase 1: Establish short guards and lite/full script modes

Introduce `testing.Short()` guards at shared heavy fixtures and heavyweight
entries: real `go build`/git archive, daemon or process exec suites, Node and
Playwright harnesses, and long sleep/timeout coordination. Guard before costly
setup, including shared setup that would otherwise run before the guard.
Retain pure unit and fast in-memory httptest/serialization coverage in lite.

Extend the existing shard script with a `lite` prefix that composes with every
existing selector (`lite all`, `lite mcp I N`, `lite wsdashboard I N`,
`lite rest I N`, `lite long`), while retaining shard selectors, partition
guarantees, uncached execution, and the 30m timeout. Lite supplies `-short` in
direct paths and `-test.short` in compiled-batch paths. The existing bare
selectors stay the full modes, never supply `-short`, and keep their current
package selection; no separate `heavy` mode is added. `verify` takes no
`lite` prefix: `-short` skips at run time and leaves the listed inventory
unchanged, so `lite verify` is rejected as an invalid selector. Keep flag forwarding
intact, including targeted race arguments, and update
`TestCITestShardSelection` for the new argument lists.

Update ws-mcp Level 1 and relevant worker/PR verification guidance to use lite
plus targeted race checks instead of full race sweeps for trivial changes.
Document full CI/release commands and existing separate long selection.
Build-tag isolation and its CI wiring remain Phase 2 work.

Verification on w5090: run lite with a warm compile cache. Pass bar per
`(1863)=a`: `lite` for cmd/ws-mcp and for internal/wsdashboard each completes
within 60 seconds; record module-wide `lite all` elapsed time. Record elapsed
time and active/skipped test evidence for representative cmd/ws-mcp, wsdashboard,
wswhiteboard, wsagent, and mcp packages; confirm no heavy fixture side effects
in short mode and that fast unit/httptest/serialization tests execute. Run
targeted race checks and representative full heavy entries to prove the skip
guards only affect short mode. Validate shard coverage and direct/batched
flag forwarding, including forcing a small regex byte limit. Check script
syntax, invalid selectors, timeout preservation, and documentation commands.
In the Result, classify every fixture or entry found by the evidence searches
in the representative packages as guarded or as justified fast, and list any
residual short-mode entry that still takes more than a few seconds (non-blocking
input to Phase 2's candidate list).

#### Checkpoint - 2026-11-30 (release hold, owner `(1865)=a`)

Phase 1 is **incomplete**. The owner froze develop for v0.54.1 and then
requested immediate release-priority slot yield. Work stays on
`impl/develop/pluck-defog-catty`; resume only after the lead wakes this worker
following that release. Phase 2 remains untouched. There is no Phase 1 Result
until the acceptance checks below finish.

Landed checkpoints:

- `58c52eb5d`: composable lite selectors, invalid-selector handling, direct and
  compiled-batch flag contracts; bare full selectors and the 30m timeout stay
  intact. No heavy tags or CI changes.
- `b21797e78`: pre-setup heavy fixture/entry guards, the representative fixture
  classification in `ai-docs/ref/261130-lite-fixture-inventory.md`, and ws-mcp
  routine worker/PR guidance. Native provider/status httptest cases remain
  active: their configure-only fixture is retained and actual login start is
  guarded. Runtime/wire/store behavior remains T0 with no production edits.
- Independent lite review found three Important families: hosted exec,
  worktree hook argv, and one-shot/PiRPC fixtures launched through production
  helpers. Their shared fixtures and transitive callers were guarded in
  `b21797e78`; no Critical finding was reported. The allocated review was one
  pass. Documentation was included in that review, as approved by the lead.
- At this hold checkpoint, 28 additional repeated stream-settling guards and
  two wslive historical archive/nested-Go guards are recorded as **unverified**.
  The former target repeated 700ms settle windows; the latter came from the
  module-wide Go-process scan. Their inventory entries are updated. A broad
  full-daemon-fixture skip was considered and discarded to retain fast HTTP
  coverage; it is absent from the checkpoint.

Verification performed entirely on w5090 (no local Go build/test):

- Module-wide Go source search before editing found **zero** existing
  `testing.Short()` calls, satisfying the design reviewer's inspection note.
- Compile-only checks passed for cmd/ws-mcp, wsdashboard, wswhiteboard,
  wsagent, mcp, and wsrsrc after package-asset generation.
- `go test -count=1 ./internal/wsrsrc -run TestCITestShardSelection -v`
  passed: test execution 0.802s, command wall 1.034s. This includes lite/full
  direct flag forwarding, invalid lite selectors, and forced 20-byte batch
  contracts with race/parallel/short forwarding. Local `bash -n` and
  `git diff --check` also passed.
- `bash scripts/ci-test-shard.sh verify` passed in 14.861s: 57 module
  packages, 55 default, two separate long packages; mcp/4 and wsdashboard/2
  partitions have zero gaps or duplicates.
- On the updated fixture snapshot, after a successful compile-only warm-up,
  `go test -short -count=1 -timeout 5m -json ./cmd/ws-mcp` passed in
  **17.140s wall**, 164 active/93 skipped top-level tests. The cmd/ws-mcp
  absolute 60s bar is met on this snapshot. An earlier pre-fix snapshot
  passed in 25.223s, 171 active/86 skipped, including an indirect composer
  process case since guarded.
- The earlier wswhiteboard lite run passed in **115.364s wall**, 621
  active/78 skipped top-level tests. It has no absolute Phase 1 bar.
- The updated wsdashboard direct lite profile exited 1 at **301.604s wall**
  with the 5m test limit, after 856 active/243 skipped top-level completions
  (1,100 started). The dashboard absolute 60s bar is **not met**. This run
  predates the additional stream-settling guards. Another worker occupied the
  second remote slot during part of the profile; final acceptance needs a new
  warm-cache measurement after the release hold.
- An initial wsagent broad lite diagnostic failed after 206.084s test time
  on the pre-indirect-fixture-fix snapshot. Its earlier failure details fell
  outside exec.tail's 4KiB tail; a fresh captured run is required after resume.
  This is not a passing verification claim.

Measured dashboard profile residuals above three seconds (wall time per
completed top-level test, in seconds):

| Entry | Seconds |
|---|---:|
| TestAssetIDFollowsAssetContent | 49.16 |
| TestDevAssetsIDFollowsEverySourceFragment | 52.24 |
| TestWhiteboardFragmentChangesFrameAsset | 11.03 |
| TestDevAssetsIDFollowsTheServedFiles | 3.81 |
| TestAuditLiveRingCutAndStaleCursors | 3.84 |
| TestAuditCaptureKeepsUpDuringALongSearch | 6.57 |
| TestAuditSpanScanWork | 3.43 |
| TestBoardTopicsStreams | 12.76 |
| TestBootstrapPromptVisibilityGate | 6.12 |
| TestBootstrapPromptShowsInPlainFolder | 4.13 |
| TestUserCommandRootScopedSSEFanOut | 4.42 |
| TestDaemonShutdownFencesTheCredentialWriter | 3.07 |
| TestDevAssetsShowEditsWithoutARestart | 3.46 |
| TestEntryRowsStreams | 17.69 |
| TestExecJobsEventBurstWakeCost | 8.79 |
| TestRefreshTickDefersForeignInputsToTheSafetyLook | 13.60 |

Earlier wswhiteboard top-level residuals above three seconds:

| Entry | Seconds |
|---|---:|
| TestFolderCacheHitStatsIndependentOfBoardSize | 3.67 |
| TestFolderCacheIdleOpenAndOtherWriter | 3.36 |
| TestFolderCacheSharedReadersAndMutators | 4.70 |
| TestFolderCacheRevisionIdentity | 14.36 |
| TestFolderRecoveryEveryBoundary | 3.92 |
| TestFolderChangedTopicMetaRecovery | 17.16 |
| TestFolderChangedTopicMetaExactDiskBytes | 3.37 |

Resume work: inspect the asset-content/source-fragment scans and remaining
costly stream/daemon coordination, verify the unverified guards, and establish
the dashboard 60s bar while retaining fast unit/httptest/serialization cases.
Record module-wide `lite all` elapsed time and all above-few-second residuals;
that measurement has **not run**. Complete representative mcp/wsagent active
and skipped evidence, targeted race and full-heavy samples, and real forced
small-regex batching checks. Preserve full selectors and separate long policy.

Operational evidence: the first remote warm-up failed during sync with a
SHA256 mismatch before Go ran; a stable sync recovered and passed compilation.
The existing batched path rejects `-json`, so use direct Go JSON profiling and
`-v` for actual batched script execution. The final focused job
`exec_sequence-equal-boggle` was explicitly stopped via `ws/exec.stop` on the
lead's release-priority instruction before dashboard-script/full/race stages
completed. Its fetch did not run; no local fetch temp directory remained.
The timings above were preserved from its emitted output. No further remote
job, merge, or push is authorized during the hold.

#### Checkpoint - 2026-11-30 (macOS resume)

Phase 1 still requires acceptance on w5090. The resumed worker added short
guards for the measured dashboard asset rebuilds before the expensive work.
The shared dev asset fixture skips before copying both source trees. The
embedded asset identity scan skips before its repeated builds. Embedded asset
page and stream delivery coverage remains active. The fixture inventory was
split into linked files under 40,960 bytes, preserving every prior row.

The macOS worktree could not resolve the configured `w5090` name. The
local Windows SSH hop timed out and the Parallels control service was
unavailable. No Go tests ran. Resume on a host with the configured
`sys_lock` runner, remeasure the dashboard and cmd/ws-mcp warm-cache budgets,
then complete the module profile, representative full and race samples,
and real batching evidence. Phase 2 remains pending.

The branch-wide size audit against `d8419234e` found 15 previously oversized
paths that grew in the office checkpoint and one Go test file that crossed
40,960 bytes. The resumed asset guards and inventory split introduce no size
violations. Resolve the inherited growth before final acceptance.

#### Checkpoint - 2026-11-30 (local macOS Go verification)

The lead authorized local Go tests on macOS because the V3 rule applies to
the office Windows host. Tests ran on an arm64 Mac15,9 with Go 1.26.2 and
`WS_PLAYWRIGHT_MODULE` unset. The generated embedded workflow packages
passed their generation check. The checked-in frontend placeholder was
used for these runs.

- Warm cmd/ws-mcp lite passed in **39.06s wall**, 131 active and 126
  skipped top-level tests after guarding real hosted Werk and companion
  daemons and Git-backed tracker fixtures.
- Warm wsdashboard lite passed in **188.95s wall**, 1,236 active and
  1,094 skipped top-level tests on the previous fixture snapshot. The
  initial snapshot hit its 300s test timeout after an audit scan
  wall-clock benchmark assertion. That benchmark is full-only because
  it repeats multi-second timing loops. No assertion thresholds changed.
  The latest disk-backed daemon fixture guards and module-wide run
  are pending. Dashboard has not met its 60s bar.
- Shard `verify` passed in 49.80s. It found 57 packages, 55 default and two
  long, with complete, nonoverlapping MCP and dashboard partitions.
  `TestCITestShardSelection` passed, including direct flags, 30m timeout,
  invalid lite selectors, and the mocked compiled path.
- Real `CI_TEST_SHARD_MAX_RUN_BYTES=20 bash scripts/ci-test-shard.sh lite
  wsdashboard 73 1329 -v -parallel=2` compiled and ran two single-test
  batches. The asset identity rebuild skipped and the embedded asset
  stream delivery test passed on that snapshot. The latter now uses
  the guarded disk-backed fixture, so recheck batching with a fast
  in-memory route case on the final snapshot.
- Targeted lite race checks passed across mcp, wsdashboard, wsagent,
  wswhiteboard, and wslive. The historical nested build, Node harnesses,
  and ACP recovery subtests skipped. Fast MCP routing, dashboard stream
  and terminal checks on that snapshot, ACP classification, and wslive
  ring replay executed.
- Full cmd/ws-mcp binary build and execution, dashboard Node capsules,
  asset source-map rebuild, SSE/WebSocket settling, and the relocated
  terminal first-scan test passed. The initial module profile hit one
  existing wsagent child compaction ordering failure. An isolated full
  rerun passed both the lead and child subtests. Leave those assertions
  active and check the final module run.
- The terminal holder lifecycle extraction reduced
  `terminal_routes_test.go` from 41,523 B to 38,183 B. Every path changed
  during the macOS resume is below 40,960 B or shrank from its prior
  size. Two composer shutdown race cases moved into a sibling test file.

The office checkpoint's inherited growth against `d8419234e` is listed
below in bytes. No resumed edit increased any of these files.

| File relative to agents-plugin-tool unless prefixed with ai-docs | Growth |
|---|---:|
| `cmd/ws-mcp/main_test.go` | +2040 |
| `cmd/ws-mcp/meta_cutover_integration_test.go` | +1020 |
| `internal/mcp/dashboard_page_test.go` | +204 |
| `internal/mcp/mailbox_tools_test.go` | +204 |
| `internal/mcp/ticket_index_test.go` | +204 |
| `internal/mcp/worktree_reuse_guard_test.go` | +84 |
| `internal/wsagent/account_slot_restart_failover_test.go` | +84 |
| `internal/wsagent/audit_capture_test.go` | +306 |
| `internal/wsagent/pirpc_test.go` | +420 |
| `internal/wsdashboard/cards_test.go` | +1428 |
| `internal/wsdashboard/rail_test.go` | +88 |
| `internal/wsdashboard/railscript_test.go` | +204 |
| `internal/wsdashboard/tracker_quickadd_test.go` | +1734 |
| `internal/wsdashboard/tracker_range_test.go` | +918 |
| `ai-docs/manuals/ws-mcp.md` | +898 |

#### Checkpoint - 2026-11-30 (macOS retry handoff)

Phase 1 remains open. On macOS, a warm-cache cmd/ws-mcp lite run passed in
**39.06s wall** with 131 active and 126 skipped top-level tests. At
`53fae2765`, warm-cache `ci-test-shard.sh lite wsdashboard -json` passed in
**53.94s wall** with 1,176 active and 1,154 skipped. The run overlapped the
earlier module diagnostic. A second run, with two module processes active
and the endpoint assertion split described below, passed in **69.67s
wall** with 1,177 active and 1,153 skipped. The final snapshot needs an
uncontended dashboard timing and w5090 still needs its hardware timing.
The last dashboard profile had three top-level entries at or above 3s.

| Entry | Seconds |
|---|---:|
| TestProxyDrainReleasesTheLockBeforeACallThatOutlivesTheBudgetEnds | 4.74 |
| TestEntryAndPanelStreamWaitsPastQuietWindow | 4.20 |
| TestSessionLifecycleIndexSidecarAndClockContract | 3.01 |

- The final four-batch exercise used
  `CI_TEST_SHARD_MAX_RUN_BYTES=20 bash scripts/ci-test-shard.sh lite
  wsdashboard 73 637 -v`. Asset rebuild and disk-backed support handler
  cases skipped. The in-memory companion persona handler and model file
  protection cases passed. The dashboard in-memory handler and whiteboard
  topic-ticket round trip also passed under targeted lite race checks.
- Bare full `wsdashboard` ran the disk-backed page, lock, version-policy,
  polling, and relocated terminal first-scan samples. The endpoint round
  trip passed in full and lite. The real daemon round trip runs as a
  subtest and only it skips in lite, preserving unknown-field decoding.
  The fixture inventory now reflects the observed transitive skips.
- The `53fae2765` module run,
  `env -u WS_PLAYWRIGHT_MODULE WS_TEST_EMBEDDED_PACKAGES=1 bash
  scripts/ci-test-shard.sh lite all -json`, passed dashboard and cmd/ws-mcp
  (75.057s and 6.096s package elapsed respectively) and passed the previously
  failing compaction restore case. It failed
  `TestExpiryAbortsOnSameSecondCompletedTurn` at
  `internal/wsagent/park_race_regression_test.go:480`. The isolated
  `go test -short -count=1 -timeout 90s -v ./internal/wsagent
  -run '^TestExpiryAbortsOnSameSecondCompletedTurn$'` reproduced the same
  descendant-closed assertion. The assertion and wsagent runtime sources
  are unchanged from the branch base. The case remains active.
- Module verification cannot pass with this repeated failure. The
  already-started processes retain their raw results under
  `/private/tmp/ws-lite-66d3c860/`. The latest module run is
  `exec_stew-ageless-eldest` (`all-final.json` and `all-final.time`).
  The earlier diagnostic is `exec_crumb-shut-jargon` (`all-first.json`
  and `all-first.time`). The log summarizer `profile.py` there emits
  package totals, active/skipped counts, and every top-level entry at or
  above 3s. The latest module run finished in **1,292.98s wall** with
  wsagent as the sole failed package among 55. Wswhiteboard passed with
  621 active and 78 skipped in 334.318s package elapsed. Wsagent finished
  in 378.638s package elapsed with 1,461 passing, 51 skipped, and one
  failure. MCP passed in 1,290.128s package elapsed with 1,662 passing and
  78 skipped. The [macOS module profile](../../ref/261130-lite-module-profile-macos.md)
  records the representative counts and all 181 top-level entries at or
  above 3s.

The earlier macOS module diagnostic then finished in **1,585.48s wall**,
exiting 1 on the compaction restore failure recorded above. On that earlier
snapshot, MCP passed in 1,581.678s package elapsed with 1,662 passing and
78 skipped. The wsagent expiry failure from the later module run
remains the blocker.

The 15 inherited size deltas are listed in the preceding checkpoint.
Resumed paths meet the size limits or shrank from their previous sizes.
The branch adds zero CSS `:has(` lines.

### Result (55ca4ccb3) - 2026-11-30

Phase 1 landed short-mode guards, composable lite selectors, and routine
verification guidance. The lead approved local macOS acceptance in place
of w5090. With a warm compile cache, cmd/ws-mcp lite passed in **39.06s
wall** with 131 passing and 126 skipped. Final-snapshot dashboard lite
passed in **47.17s wall** with 1,177 passing and 1,153 skipped in the
uncontended run. Both meet the 60s bar. These timings used arm64 macOS
and Go 1.26.2, with `WS_PLAYWRIGHT_MODULE` unset.

The module diagnostic took 1,292.98s wall. The [macOS module profile](../../ref/261130-lite-module-profile-macos.md)
records its 55 packages, representative counts, and all top-level
residuals at or above 3s. Wsagent's
`TestExpiryAbortsOnSameSecondCompletedTurn` caused the sole package
failure. An isolated initial branch rerun reproduced the assertion.
The matched isolated baseline (`d8419234e`, the develop merge base) and
implementation (`55ca4ccb3`) each passed once, then passed 35 repeats
with `GOMAXPROCS=2` and 120 with the default scheduler. The failing test,
its harness helpers, and all Go runtime source match the baseline. The
earlier failure could not be reproduced in the matched comparison, and
the source comparison found no changed path for the isolated assertion.
The case stays active. The lead authorized proceeding with this
intermittent failure outside the split's scope.

Shard verification proved coverage for 57 packages, with 55 default
and two long, and zero gaps or duplicates for both test-level partitions.
`TestCITestShardSelection`, invalid lite selectors, script syntax, four
real compiled batches at a 20-byte regex limit, and targeted race checks
passed. Full samples exercised real binary builds, daemon lifecycle,
Node, asset rebuilding, and stream coordination. The lite samples
retained fast in-memory HTTP and endpoint and ticket decoding. The
[fixture inventory](../../ref/261130-lite-fixture-inventory.md) records
guard placement and retained fixtures. The moved terminal test file is
38,183 B, and the inherited oversized-file deltas are recorded above.
The allocated Phase 1 lite review was completed at the office checkpoint.

### Phase 2: Isolate selected heavy suites and enforce CI coverage

Depends on Phase 1's landed Result and established lite/full behavior. Move
standalone E2E and multi-binary build suites behind `//go:build heavy`. The
tagged set is the verified candidates above (as their dependencies allow)
plus suites meeting a selection criterion the implementer derives from Phase
1's recorded timings; record the criterion and the final tagged list in the
Phase 2 Result, which bounds the phase. Extract heavyweight tests from mixed
files where needed; retain shared fast helpers and existing OS constraints.
Keep Phase 1 guards for remaining heavy entries rather than tagging every
test file.

The full selectors (`all`, `rest`, `mcp`, `wsdashboard`, `long`, `verify`)
inject `-tags=heavy` themselves, so existing callers such as the CI matrix
and `ai-docs/ship/ws.md` release pre-flight stay correct without edits; the
`lite` prefix never sets the heavy tag. Propagate the tag through package/test
discovery (`select_pkg_test_names`), shard selection, compiled batches, and
coverage verification (`verify_shards`) so tagged tests are actually
scheduled; `verify` checks both the untagged lite inventory and the
heavy-tagged full inventory.

Wire `.github/workflows/ws-mcp-ci.yml` so the existing matrix shards remain
the full/heavy lane (no `-short`) and add a lite lane as a separate job using
race checking on lite packages where practical. The lite job always runs on
pull requests and on `workflow_dispatch`, including the ship flow, so the
release gate's allowed skips stay exactly the two named long jobs; the
`windows_shard` input filters only the heavy matrix. Update
`TestCIReleaseLongSkipGate` and the workflow contract tests to match. The
lite job runs on ubuntu only (Windows coverage stays in the full matrix),
reuses the matrix setup its tests need (Node, frontend build, embedded
packages and their env), and narrows race scope as needed to fit the
existing job time cap.
Preserve current platform coverage and the separate long policy. Keep CI's
current Playwright posture (no provisioning is authorized). Align CI/release
verification guidance with the final tagged command paths.

Verification: compare default and heavy-tagged test inventories and account
for every extracted heavy test in CI's selected shards, with zero gaps or
duplicates within each lane (shared fast tests may run in both lanes). Run
lite and tagged full coverage on w5090 and obtain Windows CI evidence for
platform-constrained suites. Demonstrate on w5090 that representative tagged
suites really execute with required Node/browser and historical-binary
prerequisites, rather than only compiling or skipping. Confirm full/release commands select
heavy tags and preserve the existing long choice. Record runtime comparisons,
partition verification, targeted race results, and any remaining expensive
short-mode work before declaring the split complete.

#### Verification checkpoint (27c1c9c8f) - 2026-11-30

The implementation and one-pass review fixes are committed. The
[heavy inventory and verification checkpoint](../../ref/261130-heavy-test-inventory.md)
records the selection criterion, test-to-shard mapping, macOS verification,
and Windows cross-compilation. The embedded fixture now launches the pinned
historical daemon and passes the hosted launcher step. Its later
post-reupgrade tracker hook assertion failed in the full cutover selection
and in the single-test retry. The module runs also reproduced the child
compaction restore ordering failure. Phase 2 still needs the failed fixture
verification and native Windows CI evidence before closure.

### Result (0d7ef4a45) - 2026-11-30

The full selector and CI matrix now include 51 tagged tests. Lite keeps
the existing fast paths and uses an unconditional Ubuntu job with
targeted race checks. The release gate requires lite success and retains
the two named long-job skip exceptions.

Selected suites exercise standalone CLI daemon and binary behavior,
pinned historical compatibility, and dashboard Node and asset-rebuild
fixtures with work above three seconds in Phase 1 profiles. The
[heavy inventory](../../ref/261130-heavy-test-inventory.md) lists each
test and its CI shard. The full inventory matched the merge-base
inventory for all three affected packages. Both lane partitions verified
57 packages, including the two long packages, with zero gaps or
duplicates. The 20-byte batching check executed a tagged Node test and
an untagged workspace test in distinct compiled batches. Selector and
release contract tests, tag-rejection checks, and targeted lite race
checks passed.

The independent lite review caught missing assets in the pinned
historical binary and caller build-tag overrides. Both were fixed. The
uncorrected merge-base fixture failed while staging the pinned launcher.
The asset-only control reached re-upgrade with no imported hook cursor.
The final fixture seeds the legacy hook cursor before upgrading and
retains the original delivery and reload assertions.
`TestMetaCutoverPinnedOldBinaryAgainstFencedState` executed and passed
in 35.37 seconds on macOS. The full CLI package and the tagged historical
summary fixture also passed.

The original concurrent module runs finished in 1,196.04 seconds for lite
and 1,350.45 seconds for full, with failures recorded in the inventory.
Sequential macOS reruns passed for `wsawake`, `execjob`, `wsagent`, and
`cmd/ws-mcp`. The remaining full dashboard failure,
`TestPiNativeRespondValidation`, reproduced with the same error on the
merge base. The parallel teardown case passed on both trees. The
[Phase 1 profile](../../ref/261130-lite-module-profile-macos.md) retains
the warm-cache measurements and remaining expensive short-mode cases.

Shell and workflow YAML syntax checks passed. Windows amd64
cross-compilation and module-wide vet passed in both lanes. The lead
accepted local macOS testing and Windows cross-target checks for this
phase. Native Windows execution follows in CI after integration.
