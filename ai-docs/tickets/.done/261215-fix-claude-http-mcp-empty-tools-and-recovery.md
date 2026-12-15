---
title: '데몬 핫스왑 후 Claude HTTP MCP 빈 도구 테이블("tools":[]) 감지 및 wsagent 복구 강화'
related:
  261215-fix-lead-compaction-restart-deadlock-and-budget: "adjacent — shares runner_reattach.go replayDone; defer restartIfDue compaction-gate bypass for mcpStale until that ticket lands"
  261215-fix-daemon-swap-start-backend-cancel-and-defer: "adjacent — shares runner_recovery.go restartProcess stopping guard"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: d98d2262a673c3b3
sage-review-completeness-reviewed: d98d2262a673c3b3
completed: 2026-12-15
---

# Detect Empty Claude HTTP MCP Tool Tables ("tools":[]) and Harden wsagent Recovery

## Background

During live dogfooding of a daemon hot-swap, a surviving `epoch=1` Claude CLI child (`id:speakgroggyemployedfernlike`, `WorkerHTTPMCP: true`, launched with `--tools ""` under `ExecCutover` + `FSCutover`) reattached after the swap and emitted `system/init` with `"tools":[]` while reporting `"mcp_servers":[{"name":"ws","status":"connected"}]`. Every `mcp__ws__*` tool call failed locally inside Claude CLI in 1–8 ms. Waking the child via `ws/mailbox.send` routed to the same broken process, which exited in 1.36 s with `stop_reason="end_turn"` and an empty reply (`(no final message)`).

Existing and adjacent fixes do not cover this failure mode:

- `bb17d9b767ee` (`agents-plugin-tool/internal/werk/mcpclient.go:89-93`) disables keep-alives and proxies on `werk.MCP`'s default `http.Client` for Go callers, which does not apply to external Claude CLI processes talking to `/mcp/session` through their own HTTP client.
- `261215-fix-lead-compaction-restart-deadlock-and-budget` addresses replayed lead compaction deadlocks, queued lead compaction persistence, and `retired_summary_restart` summary budgets.
- `261215-fix-daemon-swap-start-backend-cancel-and-defer` cancels in-flight `startBackend` handshakes on `BeginShutdown` and defers unstarted turns across a swap, rather than an already-running child whose MCP tool table is empty.

Three verified `wsagent` recovery gaps cause this wedge:

1. **Silent empty `ws` tool tables on `system/init`:** `checkClaudeInit` (`agents-plugin-tool/internal/wsagent/claude.go:721-782`) only enforces upper-bound allowlists (`extra` tools, extra `mcp_servers`, extra `plugins`, wrong `permissionMode`) and kills the child on error via `Event{Fatal: err}` (`claude_events.go:105-106`, `stream.go:309-311`, `runner_events.go:188-202`), while `leadInit` (`claude_events.go:400-421`) skips `checkClaudeInit` completely. Neither detects missing `mcp__ws__*` tools on live `system/init`, nor does a live `system/init` carrying present `mcp__ws__*` tools emit any availability signal (today only a successful `tool_result` emits `Event{MCPToolsAvailable}`, `backend.go:578`, `claude_results.go:119-121`).
2. **False recovery clear on `MCPStatus() == MCPConnected`:** `checkMCP` / `mcpChecked` (`agents-plugin-tool/internal/wsagent/runner_recovery.go:161-295`) treats `ReconnectMCP` + `MCPStatus() == MCPConnected` as full recovery (`:251`, `:268-272` calling `c.mcpConnected(s.Name)`), even though `mcp_status` (`MCPServer` at `backend.go:275-278`) returns only server `name` and `status` with no tool list. When `system/init` already arrived with `"tools":[]` and the model ends the turn with 0 tool calls (or 1 failed call before the 2-strike check at `:229-240`), `c.mcpBroken` is cleared (`:151-153`) and the next turn hits the same broken process.
3. **Missing post-replay MCP check on rejoin wait-miss and incomplete `replayDone` restart gate:** `restoreWorkerMCP` (`agents-plugin-tool/internal/wsagent/worker_rejoin.go:60-62`) logs `"missed wait before restoration"` when `c.r.takeMCPWaitMiss(rec.MCPToken)` is true without scheduling a post-replay MCP check, `runner_lead_start.go:290-292` (the `attach && rec.MCPToken != ""` branch) does not check `takeMCPWaitMiss` at all, and `replayDone` (`agents-plugin-tool/internal/wsagent/runner_reattach.go:373-473`, `:461`) only checks `(c.mcpStale || c.cutoverStoreGone()) && c.restartIfDue()` without checking `c.mcpRestartDue()`.

## Decisions

- **Compatibility Tier: T0 transparent (`ai-docs/manuals/release-compatibility.md`).**
  - All changes stay internal to `agents-plugin-tool/internal/wsagent/`'s in-memory event and recovery state machine (`Event` in `backend.go:477-646`, MCP recovery fields on `conv` in `runner_conv.go:515-532`). Zero MCP tool schema, `/mcp` hello, `/mcp/session` HTTP wire, on-disk `Record`, or plugin manifest changes.
- **Non-fatal live `system/init` ws-tool check (separate from `checkClaudeInit`):**
  - Keep `checkClaudeInit` (`claude.go:721-782`) strictly for fatal security/authority over-permission checks (extra tools, MCP servers, plugins, or wrong `permissionMode`).
  - Add a dedicated non-fatal `ws` MCP tool-presence check for both worker init (`claude_events.go:96-123`) and `leadInit` (`claude_events.go:400-421`; pass `replayInit bool` into `leadInit` from `mapEvents` at `:84-86`), running **only** when `!replayInit && init.Tools != nil`. Checking `init.Tools != nil` distinguishes an explicit `"tools":[]` array from an omitted `"tools"` field in synthetic test fixtures (`workerMCPInit` at `worker_mcp_recovery_test.go:9-11`, `mcpInitLine` at `lead_recovery_test.go:17-20`), and gating on `!replayInit` preserves holder replay stripping (`claude_events.go:97-104`, pinned by `TestClaudeInitHolderReplayRetiredWSTool` at `claude_init_replay_test.go:27-51`).
  - **Worker expectation gate:** `m.spec.WSMCP != nil && len(m.spec.Profile.WSTools) > 0 && (m.spec.workerDirectTools == nil || len(m.spec.workerDirectTools) > 0)` (`backend.go:46, 93`), accepting `mcp__ws__*` (`strings.HasPrefix(tool, "mcp__"+claudeNamePart(ReservedMCPServer)+"__")`). Never triggers for `WebResearchOnly` or `Ephemeral` launches because `ClaudeBackend.Start` clears `spec.WSMCP` (and `spec.Profile` for `Ephemeral`) (`claude.go:786-798`).
  - **Lead expectation gate:** `m.spec.MCPSession != nil || m.spec.WSMCP != nil`, accepting `mcp__ws__*` or legacy `mcp__plugin_ws_ws__*` / `mcp__plugin_wsflow_wsflow__*` (`hostedPluginPackages` at `hosted_plugins.go:16`, `claude_results.go:135-153`) for leads rejoined from an older daemon.
  - **Missing `ws` tools on live init:** Add an internal `MCPToolsMissing string` field to `Event` (`backend.go:568-578`, alongside `MCPCheck`, `MCPRefresh`, and `MCPToolsAvailable`). When expected `ws` tools are absent **and the same init's `mcp_servers` reports `ReservedMCPServer` with status `connected`** (the incident shape; matches `5d9271ccb2`), emit `Event{MCPCheck: true, MCPRefresh: ReservedMCPServer, MCPToolsMissing: ReservedMCPServer}` **and** suppress emitting `MCPConnected` for `ReservedMCPServer` (`"ws"`) from `claudeMCPEvents(init)` (`claude_events.go:423-432`) on that init so `mcpReported` (`runner_recovery.go:118-134`) does not prematurely call `c.mcpConnected("ws")` and clear `c.mcpBroken`.
    - The missing check never fires when `ws` reports `failed` (already handled by `mcpReported` -> `checkMCP` at `runner_recovery.go:118-134`) or a still-connecting status (left to the existing unseen-pending rule at `runner_recovery.go:124-127`), or when `ws` is not listed.
    - *Rejected:* returning an error from `checkClaudeInit` (triggers `Event{Fatal}` at `stream.go:309-311` and `runner_events.go:188-202`, killing the process and crashing the active turn instead of allowing `mcp_reconnect` or idle restart).
  - **Present `ws` tools on live init (owner `(4179)`=a):** Emit a distinct init-derived signal - a new internal `Event` field (e.g. `MCPInitToolsPresent string`), **not** `Event{MCPToolsAvailable}` - for `ReservedMCPServer`, so a healthy replacement process (or recovered live init) immediately clears `c.mcpInitToolsMissing["ws"]` without waiting for a later non-error `mcp__*` `tool_result` (`claude_results.go:119-121`). The signal clears neither `c.mcpToolBroken["ws"]` nor `c.mcpToolRestarted["ws"]` (it **must never** clear `c.mcpToolRestarted`; leaving `mcpToolBroken` set keeps a deferred idle restart arming the bound at `runner_recovery.go:358-364`, otherwise a deferred restart after a 2nd-strike failure costs one extra restart). This preserves the recorded rule (`f65275218d5a`, `23faded75f87`, comment at `runner_recovery.go:313`): `mcpToolRestarted` is released only by a live, non-replay, successful MCP `tool_result`, because a replacement process can list `mcp__ws__*` tools and report `connected` while calls still return `"No such tool available"`.
    - *Rejected:* letting the init tool list release `mcpToolRestarted` (re-arms one restart per turn in that scenario - the loop `f65275218d5a` prevented).
  - **Legacy-only leads (`(4180)`):** A lead matched only by legacy `mcp__plugin_ws_ws__*` / `mcp__plugin_wsflow_wsflow__*` tools counts as present (no missing event) but emits no init-derived signal; emit it only when `mcp__ws__*` tools matched. Legacy-only leads keep today's `tool_result`-only availability path.
    - *Rejected:* naming the signal's server via `claudeMCPServer(<matched tool>)` - neither a hardcoded `"ws"` nor the derived `plugin_ws_ws` (`claude_results.go:313-322`) matches the status-report name `plugin:ws:ws`, so marking it seen via `c.mcpConnected` would make a later status-only `checkMCP` restart over a phantom server (`runner_recovery.go:214-218`).
- **Init-evicted tool tracking without false-clear on `MCPStatus() == MCPConnected`:**
  - Preserve `TestWorkerMCPToolTableRecovery`'s (`worker_mcp_recovery_test.go:99-218`) existing 2-strike mid-turn `"No such tool available"` behavior (1st failure -> `ReconnectMCP`, `wantBroken=false`; 2nd failure -> `mcpBroken`, bounded 1 idle restart via `mcpToolRestarted`).
  - Track init-evicted missing tools per server on `conv` (`c.mcpInitToolsMissing map[string]bool` in `runner_conv.go`, cleared by `clearProcessMCP` at `runner_recovery.go:138-142`, by `Event{MCPToolsAvailable}` at `runner_events.go:447-455`, and by the init-derived presence signal). When `Event{MCPCheck: true, ...}` handles a non-empty `ev.MCPToolsMissing` (`runner_events.go:456-459`), set `c.mcpInitToolsMissing[ev.MCPToolsMissing] = true` before invoking `c.checkMCP`.
  - When `checkMCP` (`runner_recovery.go:161-255`) runs for a server with `c.mcpInitToolsMissing[name]`, still attempt `ReconnectMCP(name)` once (giving Claude CLI a chance to restore tools mid-turn). In `mcpChecked` (`runner_recovery.go:259-295`), do **not** let `MCPStatus() == MCPConnected` call `c.mcpConnected(s.Name)` or clear `c.mcpBroken` while `c.mcpInitToolsMissing[name]` remains `true` — **add** `name` to `c.mcpBroken` (with `c.mcpToolBroken[name] = true`) even when `recovered[name]` is `true`, since on this path `ws` was never added (its `MCPConnected` was suppressed and the add at `runner_recovery.go:273-284` skips recovered servers), so `finishEndedTurn` -> `restartIfDue()` (`runner_events.go:815`) cleanly restarts at the first idle point even if the model ended the turn with 0 tool calls.
  - If `ReconnectMCP` succeeds mid-turn and a non-reconnect-lever `mcp__*` tool call succeeds (`claude_results.go:119-121`), `Event{MCPToolsAvailable}` clears `c.mcpInitToolsMissing`, `c.mcpToolBroken`, `c.mcpToolRestarted`, and `c.mcpBroken` (via `c.mcpConnected`) so no unnecessary restart occurs.
  - Retain the `c.mcpToolRestarted` anti-restart-loop bound (`runner_recovery.go:314, 359-364`): 1 automatic restart per unrecovered outage (`TestWorkerMCPToolTableRecovery` asserts `launch` count == 2 at `:194`).
- **Post-replay rejoin recovery:**
  - In `worker_rejoin.go:60-62` (`restoreWorkerMCP`) and `runner_lead_start.go:290-292` (the `attach && rec.MCPToken != ""` branch): when `c.r.takeMCPWaitMiss(rec.MCPToken)` returns `true`, preserve the existing log message (without leaking `rec.MCPToken`, pinning `TestHeldWorkerMCPLogsMissedStartupWait` at `worker_rejoin_test.go:819-851`) and set a loop-owned pending check flag (`c.rejoinMCPCheck = true`, cleared in `clearProcessMCP` at `runner_recovery.go:138-142`).
  - In `runner_reattach.go:461` (`replayDone`): check `(c.mcpStale || c.cutoverStoreGone() || c.mcpRestartDue()) && c.restartIfDue()`; if not restarted and `c.rejoinMCPCheck && c.proc != nil`, clear `c.rejoinMCPCheck` and call `c.checkMCP(nil, ReservedMCPServer)` (which safely no-ops when `controlsFor(c.proc).mcp == nil` at `runner_recovery.go:163-166`).
  - Accepted consequence: this forced refresh sets `c.mcpReconnectAttempted["ws"]` (`runner_recovery.go:229-236`) for the surviving process, so a later `"No such tool available"` in that same process skips the first-strike reconnect and goes straight to the bounded idle restart. Pin this in the post-replay test expectations.
    - *Rejected:* resetting the attempt after a successful post-replay reconnect - needs per-check origin tracking through the asynchronous `checkMCP` goroutine to save one reconnect before an already-bounded restart.
- **Explicitly Rejected / Deferred (Out of Scope):**
  - *Bypassing `runner_recovery.go:332` (`if c.compactPending != nil || c.compactResume { return false }`) when `c.mcpStale` is true:* Rejected here because `stopProcess("")` (`runner_events_process.go:328-337`) unconditionally wipes `c.compactPending`, `c.compactResume`, and persisted `PendingCompaction`, and `261215-fix-lead-compaction-restart-deadlock-and-budget` is actively modifying `replayDone` and `PendingCompaction` persistence. Follow up separately after that ticket lands.
  - *Adding `Mcp-Session-Id` + HTTP `404` session-not-found to `wsdashboard/proxy_http.go`:* Rejected here because `proxy_http.go` intentionally uses bearer-token synthetic `initialize` replay (`2552686ec4`, `proxy_http_test.go:475`), `werk.MCP` (`werk/mcpclient.go:25-28, 236-237`) has no `Mcp-Session-Id`/404 handling, and 4 external harnesses (Claude, AGY, Codex, Pi-RPC) have no live 404 probes in-repo. Owner `(4178)`=a: keep the current token-based transparent `initialize` replay on `/mcp/session` without an `Mcp-Session-Id` + `404` expiration protocol.

## Constraints

- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`) — follow `rule.unified-test-wait-criteria` (`wstestutil.Wait` / `WaitSignal` / `WaitContext` / `WaitDeadline`, zero new `time.Sleep`, `time.After`, or positive-budget `WaitFor`/`Deadline`; pass `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`).
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`) — T0 transparent internal `wsagent` change only.
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`).
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`).
- **Do NOT edit `agents-plugin-tool/internal/wsagent/compaction.go`** (78,889 bytes, near the 81,920-byte size limit, and actively edited by `261215-fix-lead-compaction-restart-deadlock-and-budget`).
- **Preserve the `restartProcess()` seam** (`runner_recovery.go:379-389`) for `261215-fix-daemon-swap-start-backend-cancel-and-defer` (keep `c.r.durableStopping.Load()` intact and do not weaken or bypass any `c.r.stopping.Load()` guard (pending `261215-fix-daemon-swap-start-backend-cancel-and-defer`)).
- **Do NOT modify `agents-plugin-tool/internal/wsdashboard/proxy_http.go` or `agents-plugin-tool/internal/werk/mcpclient.go`.**
- **Preserve existing test invariants without weakening assertions:** `TestCheckClaudeInit`, `TestClaudeInitHolderReplayRetiredWSTool`, `TestWorkerMCPRecovery`, `TestWorkerMCPQuietReplay`, `TestWorkerMCPToolTableRecovery`, `TestWorkerMCPCheckCompletionBarrier`, `TestLeadMCPReconnectsInStream`, `TestLeadMCPRestartsAtTheFirstIdlePoint`, `TestLeadMCPServerBackRestartsNothing`, `TestLeadMCPRestartsOnceForAServerThatNeverConnects`, and `TestHeldWorkerMCPLogsMissedStartupWait`.

## Prior Decisions

- 23faded75f87 (2026-12-10, commit): "Owner (3282)=a directive after daemon restarts evicted mcp__ws__* tools on warm hosted Claude workers while lead-only recovery left workers broken." — bearing: supports
- f65275218d5a (2026-12-10, commit): "Independent re-review identified that connected transport in a replacement process cleared the ordinary recovery bound despite tools remaining evicted." — bearing: constrains
- 5d9271ccb20e (2026-12-10, commit): "transport status can remain connected after Claude evicts tools, so preserve targeted missing-tool and explicit-lever refresh intent internally instead of relying only on failed status." — bearing: constrains
- dc8d76a401ea (2026-12-09, commit): "Derives explicit replayInit flag from a single holder.buffered snapshot and clones init to ignore only mcp__ws__* tools for adopted buffered records with WSMCP attached" — bearing: constrains
- 4343c80784d2 (2026-12-03, commit): "Classified HTTP 503 Service Unavailable in internal/werk/mcpclient.go as retryable pre-dispatch ErrNotDelivered (honoring Retry-After bounded by ConnectWait/context" — bearing: supports
- 0c31c2689f12 (2026-11-25, commit): "Give queued compaction and its requested continuation precedence over automatic restart, then recheck recovery after dispatch. Carrying pending requests through stopProcess would also affect" — bearing: constrains
- be1a630bcf26 (2026-11-23, commit): "the restart path is the existing restartIfDue used for a stale route (runner_recovery.go), so the old v0.51.0 shape (holder id changes, ExecCutoverHolder cleared by cutoverHolder(false))" — bearing: supports
- 261110-feat-ws-dashboard-headless-lead-sessions (2026-11-11, commit): "A derived check replaces the sticky flag rather than clearing the flag in mcpConnected: one source of truth (the broken list plus the per-server seen/restarted sets) cannot drift." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/backend.go, runner_conv.go, runner_events.go, claude_events.go, runner_recovery.go, worker_rejoin.go, runner_lead_start.go, runner_reattach.go, and tests |
| scope.surface | internal | Event.MCPToolsMissing and the init-derived presence field (exported fields inside module-internal package internal/wsagent), unexported conv.mcpInitToolsMissing, conv.rejoinMCPCheck, and private recovery methods; zero MCP, HTTP, Record, or manifest changes |
| scope.new_public_symbol | no | Event.MCPToolsMissing and the presence field are exported fields of an internal/ package, so it never leaves the module; other additions are unexported fields and logic |
| scope.new_type_contract | no | extends existing Event struct with internal MCPToolsMissing and presence fields and unexported conv fields |
| scope.test_surface | existing | agents-plugin-tool/internal/wsagent/ extending worker_mcp_recovery_test.go, lead_recovery_test.go, worker_rejoin_test.go, and new targeted regression tests |
| complexity.reuse_points | confirmed | checkMCP, mcpChecked, mcpConnected, mcpRestartDue, restartIfDue, clearProcessMCP, claudeMCPEvents, takeMCPWaitMiss, replayDone |
| complexity.side_effect_risk | moderate | changes live Claude init handling, MCP recovery clear guards, and post-replay rejoin checks across 8 wsagent files; bounded by !replayInit and 1-restart mcpToolRestarted cap |
| risk.correctness | moderate | coordinates mcpInitToolsMissing, mcpToolBroken, mcpBroken, and mcpToolRestarted across live init, mid-turn reconnect, and replayDone without breaking 2-strike or replay invariants |
| risk.fit | moderate | shares runner_reattach.go replayDone with 261215-fix-lead-compaction-restart-deadlock-and-budget and runner_recovery.go restartProcess with 261215-fix-daemon-swap-start-backend-cancel-and-defer |
| risk.test | moderate | requires deterministic -race wsagent tests with wstestutil waits for live empty-tools init, 0-tool-call restart, mid-turn reconnect release, and takeMCPWaitMiss rejoin |
| risk.security_or_contract | moderate | read-only init observation preserves fatal checkClaudeInit authority gates, keeps rec.MCPToken out of logs, and preserves T0 transparency |

## Phases

### Phase 1: Detect empty ws MCP tool tables on live system/init and close wsagent recovery blind spots

Implement the T0 `wsagent` changes and unit/integration tests covering:

1. **Event & state wiring (`backend.go`, `runner_conv.go`, `runner_events.go`):**
   - Add `MCPToolsMissing string` and the distinct init-derived presence field (e.g. `MCPInitToolsPresent string`) to `Event` (`backend.go:568-578`).
   - Add loop-owned `mcpInitToolsMissing map[string]bool` and `rejoinMCPCheck bool` to `conv` (`runner_conv.go:523-532`), cleared in `clearProcessMCP` (`runner_recovery.go:138-142`).
   - In `conv.handle` (`runner_events.go:447-460`), clear `c.mcpInitToolsMissing[ev.MCPToolsAvailable]` on non-quiet `Event{MCPToolsAvailable}`; on the non-quiet init-derived presence signal clear only `c.mcpInitToolsMissing` for that server (never `c.mcpToolBroken` or `c.mcpToolRestarted`); and record `c.mcpInitToolsMissing[ev.MCPToolsMissing] = true` (when non-empty) before `c.checkMCP` on non-quiet `Event{MCPCheck}`.
2. **Non-fatal Claude init detection (`claude_events.go`):**
   - Pass `replayInit` into `leadInit` (`:84-86, :400-421`).
   - When `!replayInit && init.Tools != nil`, check the worker expectation gate (`WSMCP != nil && len(Profile.WSTools) > 0 && (workerDirectTools == nil || len(workerDirectTools) > 0)`) or lead expectation gate (`MCPSession != nil || WSMCP != nil`).
   - Emit the init-derived presence signal for `ReservedMCPServer` when `mcp__ws__*` tools are present (legacy `mcp__plugin_ws_ws__*` / `mcp__plugin_wsflow_wsflow__*` lead matches count as present but emit no signal); when expected `ws` tools are absent and the same init reports `ReservedMCPServer` as `connected`, emit `Event{MCPCheck: true, MCPRefresh: ReservedMCPServer, MCPToolsMissing: ReservedMCPServer}` and omit `ReservedMCPServer` `MCPConnected` from `claudeMCPEvents(init)` (`:423-432`).
3. **Recovery false-clear prevention (`runner_recovery.go`):**
   - In `mcpChecked` (`:259-295`), when `c.mcpInitToolsMissing[name]` is true, do not let `MCPStatus() == MCPConnected` call `c.mcpConnected(name)` or clear `c.mcpBroken`; add `name` to `c.mcpBroken` even when `recovered[name]` is true (and `c.mcpToolBroken[name] = true`) while preserving the 1-restart `c.mcpToolRestarted` bound (`:314, :359-364`) and existing 2-strike `TestWorkerMCPToolTableRecovery` behavior.
4. **Post-replay rejoin recovery (`worker_rejoin.go`, `runner_lead_start.go`, `runner_reattach.go`):**
   - Set `c.rejoinMCPCheck = true` alongside `takeMCPWaitMiss(rec.MCPToken)` in `restoreWorkerMCP` (`worker_rejoin.go:60-62`) and in `runner_lead_start.go:290-292` (logging a token-free miss notice).
   - In `replayDone` (`runner_reattach.go:461`), check `(c.mcpStale || c.cutoverStoreGone() || c.mcpRestartDue()) && c.restartIfDue()`, and if not restarted while `c.rejoinMCPCheck && c.proc != nil`, clear `c.rejoinMCPCheck` and call `c.checkMCP(nil, ReservedMCPServer)`.
5. **Verification:**
   - Add targeted regression tests in `agents-plugin-tool/internal/wsagent/` using `wstestutil` waits (covering empty `"tools":[]` on live worker & lead init with `"ws"` reporting `"connected"`, 0-tool-call turn triggering idle restart, mid-turn reconnect + successful tool call releasing `mcpInitToolsMissing` without restart, healthy replacement init clearing init-missing state, a replacement process whose live init lists `mcp__ws__*` tools while a call still returns `"No such tool available"` causing no second restart (`mcpToolRestarted` bound held), a legacy-only lead init registering no phantom `mcpSeen` entry, `ws` reporting `failed` or a still-connecting status not emitting `MCPToolsMissing`, `takeMCPWaitMiss` triggering post-replay `checkMCP` (including its consumed first-strike reconnect), and `replayDone` honoring `c.mcpRestartDue()`).
   - Run targeted `go test -race` on `agents-plugin-tool/internal/wsagent/` (covering all new and pinned tests above), `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, and `GOOS=windows go vet ./...` (via `ws/exec.shell` for narrow checks or `ws/exec.locked` for package-wide runs, host-neutral without hardcoding lock profiles).

### Result (91c53bc530) - 2026-12-15

Landed on `impl/develop/dial-clone-acorn` (`7089365e68..91c53bc5305f662ccea5701789e81a11ea292f6c`), T0 transparent, all in `agents-plugin-tool/internal/wsagent/`:

- `3c417b1cf2` spine: `Event.MCPToolsMissing`, `Event.MCPInitToolsPresent`, `conv.mcpInitToolsMissing`, `conv.rejoinMCPCheck` (cleared in `clearProcessMCP`).
- `e4e36fbeae` source: non-fatal live-init ws tool check (`initMCPEvents` / `initWSTools` in `claude_events.go`, `leadInit` takes `replayInit`; gated on `!replayInit && init.Tools != nil` with the worker/lead expectation gates; legacy-only lead tools count as present with no signal). Missing tools with ws `connected` suppress ws `MCPConnected` and emit `MCPCheck{MCPRefresh, MCPToolsMissing}`; listed `mcp__ws__*` emits `MCPInitToolsPresent`, which clears only `mcpInitToolsMissing`. `mcpChecked` no longer clears an init-evicted server on connected status or a successful reconnect (adds it to `mcpBroken` with `mcpToolBroken`; the `mcpToolRestarted` 1-restart bound holds). Rejoin wait-miss (worker `restoreWorkerMCP`, lead `attach && rec.MCPToken` branch, token-free log) sets `rejoinMCPCheck` for a post-replay check.
- `20adef2388` tests: `mcp_init_tools_test.go` (`TestClaudeMCPInitTools`, `TestClaudeMCPInitRestrictedWorker`, `TestClaudeMCPInitPresenceOnlyClearsMissing`, `TestClaudeMCPInitLegacyLeadSeen`, `TestClaudeMCPInitToolsRecovery`, `TestClaudeMCPRejoinWaitMissRefresh`).
- `91c53bc530` review repairs (3 Important from code-review-lite `29bfa65b`): post-dispatch idle `restartIfDue` in `replayDone`; failed-list rejoin probe; per-check `mcpLiveOK` so a live successful ws tool result invalidates that check's older failures and queued refreshes (`mcpAgain` now records only untargeted requests). Tests: `TestClaudeLeadRejoinBrokenMCPCurrentRouteIdle`, `TestClaudeMCPInitLiveSuccessDuringCheck`, gated-Status strengthening of `TestClaudeMCPRejoinWaitMissRefresh`.

Decisions:

- `replayDone` does not add `|| c.mcpRestartDue()` to the pre-dispatch restart gate: that would restart ahead of held input and break the pinned `TestClaudeLeadRejoinBrokenMCPCurrentRouteWaitsForIdlePoint` (`ebd9c92e42`). Instead, after held input is dispatched, a still-idle process reconsiders `restartIfDue()` before `armIdle()` (stale-route priority, compaction, and shutdown guards unchanged), covering the stranded idle-restart case.
- The wait-miss probe calls `c.checkMCP([]string{ReservedMCPServer})` (failed-server list) rather than `c.checkMCP(nil, ReservedMCPServer)`: it still forces `ReconnectMCP("ws")` on a connected transport, but a reconnect already attempted during replay can no longer turn the probe into a false second strike; an actual later `"No such tool available"` still finds the consumed first strike.

Reviews: code-review-lite (worker, `f4175c6d`) clean; lead code-review-lite (`29bfa65b`) 3 Important, all fixed in `91c53bc530`; delta code-review-lite (`9b13e0e3`) clean; code-review-performance (`42f38d21`) clean.

Verification:

- `go test -race -count=3 ./internal/wsagent/ -run <22 new + pinned tests>` (incl. `TestCheckClaudeInit`, `TestClaudeInitHolderReplayRetiredWSTool`, `TestWorkerMCP*`, `TestLeadMCP*`, `TestHeldWorkerMCPLogsMissedStartupWait`, `TestClaudeLeadRejoinBrokenMCPCurrentRouteWaitsForIdlePoint`): pass x3.
- `go test -race -count=1 -timeout 40m ./internal/wsagent/...` at `91c53bc530`: exit 1, sole failure `TestCheckoutReleaseOccupancyCountsClosedLiveProcess` with `git rev-parse --show-toplevel: signal: segmentation fault` (host git subprocess crash; an earlier full run's sole failure was `TestWorkerLifecycleCapturesHolderIdentityAndSyntheticEnd` with `not a git repository`). Both pass `-race -count=3` in isolation and do not touch changed code; classified as environmental flakes.
- `GOOS=windows go vet ./...`: exit 0. `go test -count=1 ./internal/wstestutil/...` (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`): ok. `go vet ./internal/wsagent/`: exit 0; `gofmt -l` lists only pre-existing `runner_final_reply_test.go`; 0 new warnings.
