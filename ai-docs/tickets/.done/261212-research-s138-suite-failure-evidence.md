---
title: 리뷰 스윕 138 전체 검증 실패 근거와 복구 조사
related:
  261204-bug-go-test-orphan-holders-and-tmpdir-leak: teardown theme only; exact Sweep 138 causes not proven
completed: 2026-12-25
---

# Sweep 138 suite failure evidence and recovery investigation

## Background

This ticket is a settled evidence and stop-anchor record for graded range review Sweep 138 on pinned clean `develop` (`12a7e855b3ca40816aa20837124119a1eb3c001b`), covering the exact range `0ed9c4236914fef0db91e581ddb5e860a2fce597..12a7e855b3ca40816aa20837124119a1eb3c001b` (26 commits including 8 merges, 77 files, `+5226/-3993`). It is not new implementation authority and carries no phases or Open Decision Queue.

Preserved source reports:
- Independent graded range review report: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/review-paths/cd89e08d-01-findings.md`
- Suite runner report: `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc/report-paths/a4c80e5d-01-suite138.md`

### Reviewed SHA vs. unmerged repairs

All findings `S138-F1` through `S138-F4` are established at the pinned reviewed SHA `12a7e855b3ca40816aa20837124119a1eb3c001b`. Unmerged repairs exist outside the pinned head:
- Count repair `2e25672a49` (`2e25672a49bf2efa6b9dbfdfe081d51572e8a532`, unmerged)
- Weather repair `06036efaed` (`06036efaed6f655c3508889f348fdb50fe726fdf`, unmerged)
- MCP test `494053e2e6` (unmerged; independently reviewed as `Important` because its regression check is nondiscriminating)

No Sweep 138 finding (`S138-F1`..`S138-F4`) is closed by these unmerged repairs.

## Evidence Matrix

| Item | Severity / Status | Named Paths & Sites (from reports) | Relevant Manuals |
|---|---|---|---|
| `S138-F1`: Floor-only finished history can block all new hosted launches | Important | `agents-plugin-tool/internal/execjob/hosted_launch.go:548-561`, `hosted_retention.go:177-193`, `hosted.go:257-279,442`, `hosted_retention_test.go:267` | `ai-docs/manuals/performance.md` |
| `S138-F2`: Unattended precipitation holds capable native gallery at 60 fps | Important | `agents-plugin-tool/frontend/src/scenery/scenery-host.ts:191,349-352` | `ai-docs/manuals/performance.md` |
| `S138-F3`: Dashboard refresh scales with all retained jobs up to 4,096 ceiling | Important | `agents-plugin-tool/internal/execjob/hosted_types.go:316-322`, `hosted_hud.go:124-178`, `cmd/ws-mcp/dashboard.go:404,564-566`, `internal/wsdashboard/daemon_runtime.go:210-220`, `sse.go:982`, `assets/dashboard-stream.js:1199-1200`, `dashboard-exec-hud.js:538-626`, `exec_hud.go:289-320,450-462`, `cmd/ws-mcp/composer_exec.go:157`, `dashboard-bg-exec-monitor.js:342-405`, `exec_hud_perf_test.go:55-68` | `ai-docs/manuals/performance.md` (rules 1, 5) |
| `S138-F4` (attempt 1): `TestWorkerMCPToolTableRecovery/vanished_transport` | Critical (`exit 1`) | `agents-plugin-tool/internal/wsagent/worker_mcp_recovery_test.go:126-141` | `ai-docs/manuals/testing.md` |
| `S138-F4` (retry): `TestHostedRepeatedHolderEndsKeepTheCopyUntilADeleteSucceeds` | Critical (`exit 1`) | `agents-plugin-tool/internal/execjob/hosted_test.go:1801,1919-1924,1940,2001`, `hosted.go:963` | `ai-docs/manuals/testing.md` |
| `S138-F4` (retry): `TestProbePythonCachesByFileMetadata` | Critical (`exit 1`) | `agents-plugin-tool/internal/pythonresolve/pythonresolve_test.go:45` | `ai-docs/manuals/testing.md` |
| `S138-F4` (retry): `TestGuardedKillIsRefusedOnAStartTimeMismatch`, `TestAttachSpeaksTheHoldersOlderProtocol` | Critical (`exit 1`) | `agents-plugin-tool/internal/wsholder/manager_test.go:418,870` (cleanup failures reported at `testing.go:1464`) | `ai-docs/manuals/testing.md` |
| Suite runner shard script & log behavior | Context | `agents-plugin-tool/scripts/ci-test-shard.sh:47-50` | `ai-docs/manuals/testing.md` |

## Outcome Ledger

### Verified Findings

1. **`S138-F1` (Important) — Floor-only finished history causes durable launch blocking.** At 4,096 terminal rows, a new job can launch and finish to reach 4,097 small zero-output rows across 410 owners (at most 10 rows each, no live guards, under 100 MiB). Ordinary pruning queues no owner and the hard fallback runs only on byte pressure, removing and refusing every subsequent ordinary launch; `NewHosted` restores the same rows on restart (`hosted_launch.go:548-561`, `hosted_retention.go:177-193`, `hosted.go:257-279,442`).
2. **`S138-F2` (Important) — Unattended precipitation holds capable native gallery at 60 fps.** Precipitation predicate `intensity > .01` keeps `idle` false, holding a capable host without a pack at 60 fps instead of 30 fps even after interaction and transitions end (`scenery-host.ts:191,349-352`), with missing capable-host precipitation transition coverage.
3. **`S138-F3` (Important) — Dashboard refresh scales with all retained jobs.** The 4,096 global finished-row ceiling lets one busy owner occupy all 4,096 rows; global revisions cause enabled pages to fetch, copy, sort, encode, and parse the full retained list on coalesced refreshes, worsening hot working-set cost under `ai-docs/manuals/performance.md` rules 1 and 5. Policy `3072` remains open.
4. **`S138-F4` (Critical) — Mandatory `lite all` suite failed on both invocations as of 10:43 KST.** At clean `12a7e855b3ca40816aa20837124119a1eb3c001b`, there is no eligible cut, no accepted disposition, and no stamps (`uncleared: 0ed9c4236914fef0db91e581ddb5e860a2fce597..12a7e855b3ca40816aa20837124119a1eb3c001b`):
   - **First 4 declared commands passed:**
     1. `node frontend/build.mjs --install` (`exec_spoiler-twisty-deviancy`, 12.4s, exit 0, 59 bundles built).
     2. `npm run --prefix frontend verify` (`exec_unbuckled-kept-unzip`, 55.8s, exit 0, 3,182 tests: 3,179 passed, 0 failed, 3 skipped).
     3. `python3 scripts/generate-package-assets.py` (`exec_unbaked-dining-arrive`, 100ms, exit 0).
     4. `env -u WS_MCP_NAMESPACE -u WS_RSRC_DEV_CHECKOUT bash scripts/ci-test-shard.sh verify` (`exec_sherry-cosigner-briskness`, 3m4.6s, exit 0, 100 packages total).
   - **First `lite all` attempt failed (`exec_agent-underrate-catty`, 15m59.6s, exit 1):**
     - `TestWorkerMCPToolTableRecovery/vanished_transport` (0.14s) at `internal/wsagent/worker_mcp_recovery_test.go:141`: `reconnect=false controls=[map[subtype:mcp_status]]` (`FAIL github.com/kang-sw/devenv/internal/wsagent 292.607s`).
   - **Permitted labeled retry failed (`exec_reprogram-greeting-envelope`, 17m14.2s, exit 1) with 4 failures across 3 packages:**
     - `TestHostedRepeatedHolderEndsKeepTheCopyUntilADeleteSucceeds` (0.01s) at `internal/execjob/hosted_test.go:1940`: `the exit copy went before the retried delete answered: the retry never ran` (`FAIL github.com/kang-sw/devenv/internal/execjob 34.920s`).
     - `TestProbePythonCachesByFileMetadata` (3.00s) at `internal/pythonresolve/pythonresolve_test.go:45`: `probePython = false, Python version probe timed out after 3s: context deadline exceeded; want cached Python >= 3.10 result` (`FAIL github.com/kang-sw/devenv/internal/pythonresolve 11.329s`).
     - `TestGuardedKillIsRefusedOnAStartTimeMismatch` (0.12s) at `testing.go:1464` (`internal/wsholder/manager_test.go:418`): `TempDir RemoveAll cleanup: unlinkat .../holders/hfa81d39027dd: directory not empty`.
     - `TestAttachSpeaksTheHoldersOlderProtocol` (0.14s) at `testing.go:1464` (`internal/wsholder/manager_test.go:870`): `TempDir RemoveAll cleanup: unlinkat .../holders/he25c1be4aa68: directory not empty` (`FAIL github.com/kang-sw/devenv/internal/wsholder 22.087s`).
   - **Log availability limits:** Full shard logs are unavailable (`exec_agent-underrate-catty` was evicted from retained history at cap `200`, `WS_SHARD_LOG_DIR` was unset, and `exec_tail` retained bounded output). Only the retained excerpts above are established; no uncaptured output is inferred or invented.
   - **Unmerged repairs:** `2e25672a49`, `06036efaed`, and `494053e2e6` sit outside `12a7e855b3ca40816aa20837124119a1eb3c001b` and close no finding at the reviewed SHA.

### Confirmed Decisions

- No new product, protocol, or architecture changes are settled by this record.
- Standing user directives permit bounded bug/test fixes and technical evidence capture, but do not authorize a watermark override or reset.
- Operational constraints active for this investigation:
  - Root `develop` remains unchanged until the handler reaches a terminal state.
  - No watermark bypass, no fake concern or fake pass, and no live actions (such as daemon restart or swap).
  - Policy `3072` remains held open.
  - No production timer cap increases based on load guesses.

### Proposals

The following candidate recovery directions are **explicitly non-authoritative** and settle no contract or implementation plan:
- Coherent MCP completion barrier (for `TestWorkerMCPToolTableRecovery/vanished_transport`).
- Exec retry claim zero + callback join (for `TestHostedRepeatedHolderEndsKeepTheCopyUntilADeleteSucceeds`).
- Holder test owned-process termination join (for `wsholder` `TempDir` cleanup).
- Isolate the Python cache test from real-process budget (for `TestProbePythonCachesByFileMetadata`).

### Open Questions

- What is the separate, verified root cause of each of the 4 failure sites? (Actual Sweep 138 causality is unproven; `261204-bug-go-test-orphan-holders-and-tmpdir-leak` shares only the teardown theme, not proven causes.)
- If a narrow watermark override is pursued after assembling a concrete evidence packet, will the owner explicitly approve it?

### Rejected Alternatives

- No newly owner-rejected alternatives exist for this investigation.


## Resolution (2026-12-25)

Owner (7564)=a: documented S138 repairs are ancestors of develop HEAD (note: F4b holder-retry was not individually re-verified); closing research ticket.
