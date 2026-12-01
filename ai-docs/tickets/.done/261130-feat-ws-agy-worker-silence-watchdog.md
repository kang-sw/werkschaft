---
title: "agy 워커 무응답 워치독 확장 및 11분 폴백 타이머 추가"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8e9597068669311f
sage-review-completeness-reviewed: 8e9597068669311f
completed: 2026-11-30
---

# Extend Hosted `agy` Silence Watchdog to Workers and Add 11-Minute Fallback Timer

## Background

Merge `e0f7fed10` (`impl/develop/fix-cutover-continuation-and-idle-restore`) resolved Bug A (`exec_cutover` Turn-2 continuation on non-Claude workers) and Bug B (idle restart-restore turn removal and `LeadMailbox` race). Bug C from the sleeping-child investigation remains open and was split (`(31)=a`) into this ticket.

The current hosted Antigravity (`agy`) worker code has no silence-triggered recovery path when a model stream stops emitting activity without an in-band failure line:

1. **`agy.stall_log_check` is lead-only:** Although `loadModelWait` (`agents-plugin-tool/internal/wsagent/agy_watchdog.go:115-184`) already reads `agy.model_wait_timeout_seconds` and `agy.model_wait_retries` for both leads and workers, lines `159-162` return early when `!c.rec.Lead`, leaving `c.modelWaitLogCheck == false` on all workers. Because `agySilenceWatchdogEnabled` (`:71`) is `false` in production and `silenceTimerEnabled()` (`:199-204`) requires `c.modelWaitLogCheck && !c.modelWaitBoundary.IsZero() && !c.modelWaitContent`, `resetModelWaitTimer()` (`:278-289`) never arms `c.modelWaitC` on `agy` workers. Only in-band failure strings (`onModelFailure` at `:392`) can trigger recovery.
2. **Post-tool, mid-stream, and unconfirmed-log gaps have no fallback:** Even on hosted leads (and once `agy.stall_log_check` is enabled on workers), `silenceTimerEnabled()` stops firing when:
   - a tool batch finishes (`onModelActivity` at `agy_watchdog.go:362-363` clears `modelWaitBoundary` via `markModelWaitBoundary(time.Time{})`),
   - any model content chunk arrives in the attempt (`modelWaitContent = true` at `:365`), or
   - `headerlessStall()` (`:222-237`) returns `false` when the underlying log verdict is `agyStallUnknown` (missing/rotated/unverified `acp-worker-*.log`; `agents-plugin-tool/internal/wsagent/agy_stall_log.go#L105-L123`), which re-arms the timer indefinitely without cutting (`:480-483`).
   Those windows have no silence-triggered recovery in the current code. The existing `modelNativeIdleRetryFallback = 11 * time.Minute` at `:51` is documented in source as a ten-minute native SSE idle window plus margin; this ticket does not claim a newly reproduced transport hang or verify the installed `agy` binary's timeout guarantee.

Because non-ephemeral `agy` sessions (both hosted leads and spawned workers) launch via `agy acp --process-per-session` (`agents-plugin-tool/internal/wsagent/agy_slots.go:39`), each worker already owns an isolated ACP session ID and worker log for `locateAgyWorkerLog` (`agy_stall_log.go:126-161`).

## Decisions

- **Split scope (`(31)=a`):** Split Bug C (`agy` worker silence watchdog extension + 11-minute fallback timer + `wsflow` conservative default `0`) out of Bug A/B (`e0f7fed10`) into this standalone ticket targeting `ready/`.
- **Config key reuse & `wsflow` disable posture (`(44)=a`):** Reuse the existing `agy.model_wait_timeout_seconds` key (when `> 0`, enables both the short log-confirmed cutoff at `N` seconds and the 11-minute fallback ceiling; when `0` — the `wsflow` default in `agents-plugin-wsflow/agy-config-manifest.json:9` — disables all `agy` silence cutoffs) and extend `agy.stall_log_check` from hosted leads only to both hosted `agy` leads and workers. Update manifest descriptions (`agents-plugin/agy-config-manifest.json`, `agents-plugin-wsflow/agy-config-manifest.json`), regenerated package assets, and all 11 locale tables (`internal/wsi18n/tables/*.json`) + description digests (`internal/mcp/testdata/settings-description-digests.json`).
  - *Rejected alternative:* Adding a dedicated `agy.model_wait_fallback_seconds` integer key across `wsconfig`, both manifests, `dashboard-settings-catalog.json`, and all 11 locale tables — adds configuration surface complexity for an internal SSE idle safety ceiling when `agy.model_wait_timeout_seconds == 0` already expresses disabling the silence watchdog.
- **Worker recovery action & retry budget (`(45)=a`):** Use the same `interrupt -> backoff -> "continue"` retry loop (`agy.model_wait_retries`, default `3`) as hosted leads for both the short log-confirmed cutoff and the 11-minute fallback timer, publishing a clear diagnostic and `TurnFailed` to the parent lead if retries exhaust or if interrupt/send fails (`modelWaitTimedOut`, `interceptModelWaitTurnEnd`, `modelWaitBackoffTimedOut`, `modelWaitTurnError` in `internal/wsagent/agy_watchdog.go`).
  - *Rejected alternative:* Immediate 0-retry `TurnFailed` on 11-minute fallback expiration — skips recovery for transient 10-minute SSE idle drops where a single `"continue"` attempt can resume the worker's turn cleanly.
- **11-minute fallback non-interference guard (`(46)=ok`):** Arm/keep the 11-minute fallback timer (`11 * time.Minute`, matching `modelNativeIdleRetryFallback` at `agy_watchdog.go:51`) only while `c.modelWaitPending == 0 && len(c.approvals) == 0 && !c.ownsLiveExec()` (`exec_lifecycle.go:430-439`), pausing/stopping it whenever any tool call, permission approval, or live `exec` job owned by the conversation is active, and resetting its full 11-minute deadline on every non-quiet `onModelActivity` event (`acp_mapper.go:419-420`, including `agyRingPulse` `ws_activity` pulses at `agy.go:184`) and on `modelWaitSteered` (`agy_watchdog.go:640-644`).
  - *Rejected alternative:* Allowing the 11-minute fallback timer to run while `c.ownsLiveExec()` is true — risks falsely interrupting healthy turns that remain open alongside active `exec_run` / `exec_shell` work.
- **Release compatibility tier (`(47)=ok` — T0 transparent, patch-safe):** Reusing `agy.model_wait_timeout_seconds`, `agy.model_wait_retries`, and `agy.stall_log_check` adds no schema, wire, or store-format changes. The pre-change baseline (`e0f7fed10`) reads and preserves the existing `wsconfig.Config.Overrides` keys (`agents-plugin-tool/internal/wsconfig/config.go:40`, `setOverrideInFileRMW` at `agents-plugin-tool/internal/wsconfig/resolver.go:337-361`), and `dashboard_settings_config.go:342-344` identifies dashboard scope restrictions, while `config_manifest_parity_test.go:228-267` pins integer types, non-negative minimums, and `ws` (`120`) vs `wsflow` (`0`) defaults. That baseline ignores worker-side `agy.stall_log_check` (`agy_watchdog.go:160-162`) and has no 11-minute fallback, without failing or rewriting config. The implementation must retain this unchanged-key reader/writer contract and confirm existing-override behavior against the named baseline; the proposed new binary has not yet been implemented.

- **Explicit prior-policy supersession (`(60)`, announced consequence of confirmed `(44)`-`(46)`):** Supersedes `586c0c2cc`'s disabled raw-silence posture only for the selected guarded 11-minute fallback; supersedes `5beb97f2f`'s lead-only/in-band-only worker posture by enabling worker log checks; and supersedes `f2d4940d6`'s no-cut-after-tool-completion posture only for the separate fallback. The short log-confirmed cutoff retains its trustworthy-boundary, no-content, verified-headerless-log safeguards. The selected raw-silence ceiling can interrupt otherwise healthy model-side generation that emits no ACP activity for 11 minutes while no tool, approval, or owned live exec is pending; this follows from the already confirmed fallback choice.

## Constraints

- **Healthy-turn guards and existing disable behavior:**
  - Preserve `agy.model_wait_timeout_seconds == 0` behavior: neither silence timer nor automatic in-band retry arms; terminal failures still settle and report `TurnFailed` to the parent without interrupt/continue (`agy_watchdog.go:270-272`; `agy_watchdog_test.go:200-249, 1247-1260`). The new fallback changes only positive-timeout coverage.
  - Keep existing pauses when `c.modelWaitPending > 0` (`acp_mapper.go:419-420` `len(m.pendingTools)`) or `len(c.approvals) > 0` (`agy_watchdog.go:283, 371-378`), and pause when `c.ownsLiveExec()` (`exec_lifecycle.go:430-439`) is true for the 11-minute fallback timer (`(46)`).
  - Reset silence/fallback deadlines on every non-quiet raw ACP `session/update` activity signal (`onModelActivity`, including `agyRingPulse` `ws_activity` pulses during extended thinking at `agy.go:184`).
- **Shipped-surface & `wsflow` mirroring (`ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/wsflow-mirroring.md`):** Keep `agents-plugin/agy-config-manifest.json` and `agents-plugin-wsflow/agy-config-manifest.json` aligned (differing only in `default`, with `agy.model_wait_timeout_seconds` defaulting to `0` in `wsflow` as pinned by `TestShippedAgyModelWaitConfig` in `mcp/config_manifest_parity_test.go:228-238`). Regenerate embedded package assets via `python3 agents-plugin-tool/scripts/generate-package-assets.py` (check with `--check`).
- **Settings catalog & locale parity (`ai-docs/manuals/config-settings-ui.md`):** Because `agy.model_wait_timeout_seconds` and `agy.stall_log_check` manifest `description` strings update to describe worker coverage and the 11-minute fallback, update all 11 locale tables in `internal/wsi18n/tables/*.json` (preserving `agy.stall_log_check` cross-reference checked by `TestAgyModelWaitTimeoutLocaleTextNamesTheLogCheck` in `mcp/settings_description_digest_test.go:104-123`) and regenerate `internal/mcp/testdata/settings-description-digests.json` via `WS_REGEN_SETTINGS_DESCRIPTION_DIGESTS=1`.
- **Performance (`ai-docs/manuals/performance.md`):** Read configuration once at process start (`loadModelWait`); zero per-tick or per-turn disk reads except the existing bounded tail read (`agyStallTailBytes`) when the short log-confirmed cutoff fires and its first-firing locator scan (one directory listing, candidate metadata reads, and content scans bounded by `agyLocateScanBytes` per candidate; `agents-plugin-tool/internal/wsagent/agy_stall_log.go#L105-L161`).
- **Test execution (`no-local-go-test-v3-20261116` / `remote-build-w5090`):** Run all Go tests on remote `w5090` via `D:/sys_lock.sh remote w5090 run ... --sync ...`; never run routine `go test` locally (local fake `codex.exe` trips AhnLab V3).

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin/rsrc/, agents-plugin/skills/, agents-plugin/hooks/, agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin/config-manifest.json, agents-plugin/agy-config-manifest.json, agents-plugin/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)

## Prior Art

- `agents-plugin-tool/internal/wsagent/agy_watchdog.go`: `loadModelWait` (`:115-184`), `modelNativeIdleRetryFallback` (`:51`), `silenceTimerEnabled` (`:199-204`), `onModelActivity` (`:350-387`), `modelWaitTimedOut` (`:468-507`), `interceptModelWaitTurnEnd` (`:526-551`), `modelWaitSteered` (`:640-644`).
- `agents-plugin-tool/internal/wsagent/agy_stall_log.go`: `locateAgyWorkerLog` (`:126-161`), `parseAgyStallTail` (`:257-312`).
- `agents-plugin-tool/internal/wsagent/agy_slots.go`: `agyLaunchArgs` (`:31-41`, `--process-per-session`), `agyLogDirFor` (`:75-80`).
- `agents-plugin-tool/internal/wsagent/exec_lifecycle.go`: `ownsLiveExec` (`:430-439`).

## Prior Decisions

- 586c0c2cc (2026-11-21, commit): "Owner 00:18 KST via sub peer (1472): turn off ws's silence watchdog, because long tool-call generation on neon looks like a stall and the cancel discards the edit" — bearing: contradiction-candidate
- 5beb97f2f (2026-11-22, commit): "Lead-only: loadModelWait reads both booleans only for rec.Lead; workers keep in-band-only recovery." — bearing: contradiction-candidate
- f2d4940d6 (2026-11-22, commit): "Per the lead's fallback, the last pending tool call completing now sets a zero boundary: no silence timer and no cut until the next prompt or automatic continue" — bearing: contradiction-candidate
- 781c88c99 (2026-11-22, commit): "C2 (lead decision): the locator has no backward slack, only logs modified at or after the process start." — bearing: constrains
- 261122-feat-ws-agy-same-harness-workers (2026-11-22, Decisions): "an agy worker is admitted when, and only when, the session that spawns it runs on agy" — bearing: constrains
- 261120-feat-ws-agy-timeout-process-respawn (2026-11-22, Resolution): "The real residual is detection, not process reset." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Watchdog, runner_conv.go, runner_park.go, exec_lifecycle.go, both agy manifests, generated package assets and 11 locale tables |
| scope.surface | cross-module | wsagent timers plus package manifests and mcp/wsi18n settings descriptions; existing user-visible keys change coverage |
| scope.new_public_symbol | no | Existing agy.model_wait_timeout_seconds, agy.model_wait_retries and agy.stall_log_check reused |
| scope.new_type_contract | no | Plan adds internal timer state; no exported signature or serialized type change specified |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/agy_watchdog_test.go, agy_stall_cutoff_test.go, agy_stall_log_test.go; internal/mcp manifest and digest tests |
| complexity.reuse_points | confirmed | agy_watchdog.go modelWaitTimedOut, retryModelWait, modelWaitBackoffTimedOut and modelWaitTurnError; exec_lifecycle.go ownsLiveExec |
| complexity.side_effect_risk | high | Timer expiration interrupts a process and retries input; false detection can discard a live generated tool call |
| risk.correctness | high | Two timers share retry state and must pause through tools, approvals, live exec ownership and replay |
| risk.fit | moderate | Extends prior log-only safety policy to guarded raw silence; short cutoff must retain verified-boundary safeguards |
| risk.test | high | Requires fake-time race coverage, concurrent log isolation, retry exhaustion and lifecycle disarming |
| risk.security_or_contract | moderate | Existing config semantics and parent-visible TurnFailed change coverage; frame trace remains lead-only |

## Phases

### Phase 1: Extend Log-Confirmed Silence Watchdog to Hosted `agy` Workers & Add 11-Minute Fallback Timer

**Goal:** Enable log-confirmed headerless-stall protection on hosted `agy` subagent workers, add an 11-minute raw-ACP-silence fallback timer covering post-tool / mid-stream / unverified-log hangs across hosted `agy` leads and workers without disrupting healthy long-running turns or `exec` jobs, and keep `wsflow` disabled by default (`0`).

**Scope & Behavior:**
- **Worker log-confirmed cutoff (`internal/wsagent/agy_watchdog.go`):**
  - Remove the `!c.rec.Lead` early return gating `agy.stall_log_check` in `loadModelWait` (`:159-162`) so hosted `agy` workers read and honor `agy.stall_log_check` (keep `agy.http2_frame_trace` gated to hosted leads).
  - Ensure `newAgyLog(c.rec)` (`:210-216`) and `locateAgyWorkerLog` (`agy_stall_log.go:126-161`) accurately isolate each worker's `acp-worker-*.log` by `c.rec.SessionID` and start time when multiple `agy` sessions run concurrently under `--process-per-session`.
- **11-minute fallback silence timer (`internal/wsagent/agy_watchdog.go`, `runner_conv.go`, `runner_park.go`, `exec_lifecycle.go`):**
  - When `c.rec.Backend == BackendAgy` and `c.modelWaitTimeout > 0` (thus disabled when `agy.model_wait_timeout_seconds == 0`, including `wsflow`'s default `0`), arm an 11-minute (`11 * time.Minute`, matching `modelNativeIdleRetryFallback`) fallback silence timer during active turns (`c.turn && !c.replaying && !c.wrapHold && !c.compacting && !c.compactCommand && !c.compactInternalTurn && !c.interruptAsked`).
  - Cover all active model-wait windows where the short log-confirmed cutoff cannot fire (`modelWaitBoundary.IsZero()`, `modelWaitContent == true`, `agyStallUnknown`, or `agy.stall_log_check == false`).
  - Pause/stop the fallback timer whenever `c.modelWaitPending > 0`, `len(c.approvals) > 0`, or `c.ownsLiveExec()` is true (and re-evaluate arming when pending tools, approvals, or live exec ownership clear while a turn remains open); reset its full 11-minute deadline on every non-quiet `onModelActivity` signal (including `agyRingPulse` `ws_activity` heartbeats) and on `modelWaitSteered`.
  - Disarm cleanly on `TurnEnd`, interrupt, abort, or process exit (and include any fallback timer channel in `runner_park.go` idle-park checks so a conversation never parks while the fallback timer is armed).
  - On 11-minute fallback expiration, run the same `interrupt -> backoff -> "continue"` retry loop (`agy.model_wait_retries`, default `3`) as the short log-confirmed cutoff, publishing a clear diagnostic and `TurnFailed` to the parent lead if retries exhaust or interrupt/send fails.
- **Manifests, `wsflow` defaults, and locale/parity updates:**
  - Update `agents-plugin/agy-config-manifest.json` and `agents-plugin-wsflow/agy-config-manifest.json` descriptions for `agy.model_wait_timeout_seconds` and `agy.stall_log_check` to reflect hosted `agy` lead + worker coverage and the 11-minute fallback ceiling while preserving existing package-specific defaults (`ws` `120`, `wsflow` `0`; `agents-plugin-tool/internal/mcp/config_manifest_parity_test.go#L228-L267`).
  - Run `python3 agents-plugin-tool/scripts/generate-package-assets.py` to sync `internal/wspackage/generated/{ws,wsflow}/agy-config-manifest.json`.
  - Update `js.settings.key.agy.model_wait_timeout_seconds.description` and `js.settings.key.agy.stall_log_check.description` across all 11 locale tables in `internal/wsi18n/tables/*.json` (retaining `agy.stall_log_check` in `agy.model_wait_timeout_seconds`), and regenerate `internal/mcp/testdata/settings-description-digests.json` via `WS_REGEN_SETTINGS_DESCRIPTION_DIGESTS=1`.
- **Unit tests:**
  - Worker log-confirmed stall cutoff (`!c.rec.Lead` with synthetic worker log) and concurrent session log isolation.
  - 11-minute fallback firing after post-tool boundary clear, after `modelWaitContent == true`, on `agyStallUnknown`, and with `agy.stall_log_check == false`, including `interrupt -> continue` retry and `TurnFailed` parent report on exhaustion.
  - Non-interference tests: raw ACP activity (`onModelActivity` / `ws_activity` pulse) resets the 11m timer; pending tools (`pending > 0`), approvals, and live `exec` jobs (`ownsLiveExec`) pause/suppress false cutoffs; `agy.model_wait_timeout_seconds = 0` (`wsflow` default) disables both timers.
  - Manifest/parity/i18n/digest tests in `internal/mcp` and `internal/wspackage`; verify the unchanged-key T0 contract against baseline `e0f7fed10` and preserve zero-timeout terminal failure reporting without automatic retry.

**Verification Boundary:** Run `go vet` and `go test -count=1 ./internal/wsagent/... ./internal/mcp/... ./internal/wsi18n/... ./internal/wspackage/...` plus `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` on remote `w5090` via `D:/sys_lock.sh remote w5090 run`.

### Result (3d413c689) - 2026-11-30

- Implementation range `8f7cc4f3b..a830c596a`. Hosted workers now use the short log-confirmed cutoff, with a fresh session log locator anchored at process launch. HTTP/2 frame tracing remains lead-only.
- A separate 11-minute fallback covers active model waits, shares the existing interrupt/backoff/continue budget, and pauses for pending tools, approvals, and owned exec jobs. ACP activity and steering renew the deadline. Retry exhaustion reaches the parent as `TurnFailed`.
- The two package manifests, all 11 locale tables, and the regenerated description digest describe the new coverage. The existing config reader, writer, and dashboard scopes match `e0f7fed10` byte for byte. Manifest keys, types, and defaults also match that baseline, including the wsflow default of `0` (T0).
- The lite review identified late worker log initialization and missing tool-only pause coverage. Both were fixed in `099040b72`. The full run exposed a stale timer expectation in the reattach test, updated in `a830c596a`.

The lead authorized macOS verification in place of `w5090`. Passing commands from `agents-plugin-tool/` unless indicated otherwise:

- `go build ./internal/wsagent/... ./internal/mcp/... ./internal/wsi18n/... ./internal/wspackage/...`
- `go vet ./internal/wsagent/... ./internal/mcp/... ./internal/wsi18n/... ./internal/wspackage/...`, also with `GOOS=windows`.
- `go test -count=1 ./internal/wsagent -run '^TestAgy'`
- `go test -race -count=1 ./internal/wsagent -run 'TestAgy(StallCutoff|Fallback|WorkerFallback)'`
- `go test -count=2 ./internal/wsagent -run 'TestAgy(StallCutoffWorkerUsesItsOwnLog|Fallback|WorkerFallback)'`
- `go test -race -count=2 ./internal/wsagent -run 'TestAgy(WorkerReattach|StallCutoffWorkerUsesItsOwnLog|Fallback|WorkerFallback)'`
- `go test -count=1 ./internal/mcp -run 'Settings|Manifest|Agy'`
- `WS_REGEN_SETTINGS_DESCRIPTION_DIGESTS=1 go test -count=1 ./internal/mcp -run '^TestSettingsDescriptionsMatchTheLocaleReviewFixture$'`
- `go test -count=5 ./internal/wsagent -run '^TestACPDeadLiveFailureAfterReplayKeepsBufferedEvidence$'` passed on the implementation and starting commits.
- `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` and `git diff --check 8f7cc4f3b..HEAD` from the repository root. Manifest/locale parity, source size limits, and zero CSS `:has(` additions were also verified.

Full-suite exceptions accepted by the lead:

- `go test -count=1 ./internal/wsagent/... ./internal/mcp/... ./internal/wsi18n/... ./internal/wspackage/...` passed `wsi18n` and `wspackage`. The `wsagent` and `mcp` packages reached the default ten-minute timeout.
- The 20-minute-timeout retry completed `wsagent` with two recurring account-slot failures, `TestUnparkPreKickBarrierAdoptsDistinctSwitch` and `TestReviewFinding4_QueuedSlotAfterFailoverStagingPreferredOrPreserved`. Both reproduced with the same assertions on `8f7cc4f3b`. The first run’s `TestCompactionRestoreBundleLeadAndChildFreshExactlyOnce` child failure also reproduced there.
- The retry’s one-off ACP replay test timeout did not recur in the isolated five-run checks. The running `mcp` retry was stopped after `wsagent` repeated the baseline failures. The lead accepted the known full MCP suite timeout and the passing focused checks for closure.
