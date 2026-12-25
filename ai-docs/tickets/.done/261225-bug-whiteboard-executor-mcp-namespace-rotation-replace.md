---
title: 장기 실행 화이트보드 실행기 MCP 네임스페이스 프리픽스 회전 감지 및 자동 교체 (#441)
related:
  261223-bug-agy-mux-worker-recycle-mcp-token-stability: sibling #320 preventing AGY idle-stop Bearer token rotation; #441 detects and replaces executors on residual rotations (daemon restart, shard host replacement, non-resumable respawn, or pre-#320 daemons) and delegates to #320's retained-token reuse check when present
  261225-bug-whiteboard-execute-zero-commit-failure-detection: predecessor (#375) that surfaces zero-commit unknown-tool runs as failed with replace_executor guidance; #441 prevents the stale-prefix failure before dispatching intents
  261220-feat-sidecar-prompt-digest-auto-respawn: predecessor establishing automatic ReserveBoardSidecarReplacement -> spawn -> Admit -> BindBoardSidecarPrompt CAS -> RetireBoardSidecar replacement
  261223-feat-whiteboard-execute-replace-executor: predecessor establishing explicit replace_executor drain and retirement semantics
  261225-bug-whiteboard-held-question-leak-and-patch-preservation: concurrent whiteboard ticket; sequence implementation serially to avoid merge conflicts
  261225-bug-whiteboard-executor-playbook-read-split-under-host-cap: concurrent #376 whiteboard ticket; sequence implementation serially to avoid merge conflicts
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 2e9866f1be541ff5
sage-review-completeness-reviewed: 2e9866f1be541ff5
completed: 2026-12-25
---

# Detect and auto-replace long-lived whiteboard executor on MCP namespace rotation (#441)

## Background

During production dogfooding (#441), long-lived `whiteboard-executor` children running under AGY's ACP multiplexer were reused after their MCP tool namespace prefix rotated, causing `unknown tool: mcp_ws_<alias>_<8hex>_whiteboard_update` failures and wasted turns:

- Art session (2026-12-25 02:18Z): `mcp_ws_e0daef7a_<8hex>_whiteboard_update` rotated `a2c54e63 -> cfa6a7b2`, producing a zero-commit `noop` (caught by `#375` detection) until the lead manually passed `replace_executor: true`.
- Home Discuss session (2026-12-25 02:21Z–02:29Z): the `agy.medium` whiteboard executor (`ws_fe4a60df`) rotated its second 8-hex suffix five consecutive times across back-to-back dispatches (`e7b909a7 -> 2735eb2e -> 00c885b7 -> 330d455b -> ac7ed424`), retrying stale tool names on every turn.

Code audit established four linked root causes:

1. **Token-bound AGY tool suffix.** `agents-plugin-tool/internal/acpshard/router.go:163-171` derives a deterministic per-`reply_id` alias `ws_<8hex>` (`MCPReplyAlias`; per-child `mcpAliasForChild` at `:173-189`), and `agents-plugin-tool/internal/wsagent/acp_process.go:321-327` registers the `ws` MCP server with a Bearer token. Under AGY's multiplexer, AGY hashes `(name + URL + Authorization: Bearer <token>)` and appends a second `_<8hex>` suffix whenever the Bearer token changes (`agents-plugin-tool/internal/wsagent/agy_dialect.go:303-329`, `agents-plugin-tool/internal/wsagent/agy_router.go:143-157`).
2. **Exit-time revocation + async wake-time token minting.** On every process exit including idle-stop, `agents-plugin-tool/internal/wsagent/runner_events_process.go:264,268-270` calls `revokeToken` (`agents-plugin-tool/internal/wsagent/children.go:153-163` -> `voidMCPLocked` at `agents-plugin-tool/internal/wsagent/mcp_session.go:470-481`) and `forgetMCP` (`mcp_session.go:973-979`), clearing both the `Runner`-level `mcpTokenOf[replyID]` (`agents-plugin-tool/internal/wsagent/runner.go:536-537`) and `Record.MCPToken` (`agents-plugin-tool/internal/wsagent/record.go:395`). On the next dispatch, `ContinueBoardSidecar` (`agents-plugin-tool/internal/wsagent/board_sidecar.go:72-94`) calls `(*conv).continueBoardSidecar` (`:96-119`), which after `deliveryAdmission` calls `sendPersistent` (`:121-198`) and returns *before* the conv loop wakes the process (`agents-plugin-tool/internal/wsagent/runner_conv_kick_input.go:125-132` -> `startProcess` -> `attachMCP` at `agents-plugin-tool/internal/wsagent/runner_process.go:579-581`). That worker call always passes an empty token, and `attachMCP` (`mcp_session.go:149-167`) voids any prior entry and mints a new one, so a fresh Bearer token is minted asynchronously after admission. Only `restoreWorkerMCP` (`agents-plugin-tool/internal/wsagent/worker_rejoin.go:50`) and `runner_lead_start.go:315` reattach an existing `rec.MCPToken`.
3. **No namespace-rotation check on reuse.** `agents-plugin-tool/internal/mcp/whiteboard_execute.go:507-551` validates only the live child binding (`:501-504`) and prompt digest (`:523`), never whether the executor's MCP tool namespace has rotated or will rotate on wake. The `initialize` response at `agents-plugin-tool/internal/mcp/server.go:570-579` advertises only `capabilities: {"tools": {}}`, and a search for `list_changed`/`listChanged`/`notifications/tools` across `internal/mcp` is empty, so there is no hook to refresh stale tool names already present in the executor's conversation history.
4. **Residual trigger even after #320.** Sibling ticket `261223-bug-agy-mux-worker-recycle-mcp-token-stability` (#320) keeps the in-memory MCP token stable across resumable same-daemon AGY idle-stops, removing the common idle-recycle trigger. However, a daemon restart (wiping in-memory `mcpTokens` while idle-stopped children have `Record.MCPToken == ""`), a shard host replacement/crash (host-identity mismatch), a non-resumable process respawn, or any pre-#320 daemon still mints a fresh Bearer token while resuming an AGY conversation whose history retains the old `_<8hex>` prefix. A shard host replaced while the executor is idle is detected only after the next start (#320 `(6657)=A` verifies the physical tuple after `startChild`), so one turn can still run against the stale prefix; the latch and `#375` cover the following turns (`(7901)`).

## Decisions

- **(7890) [technical] Detect MCP namespace rotation synchronously inside `ContinueBoardSidecar` plus post-attach mismatch latching (not via a pre-call token comparison in `whiteboard_execute.go`).**
  Because an idle-stopped executor's token is already revoked at exit (`runner_events_process.go:264-270`) and the next `attachMCP` runs asynchronously after `ContinueBoardSidecar` returns (`runner_conv_kick_input.go:125-132`, `runner_process.go:579-581`), comparing tokens in `whiteboard_execute.go:523` before `ContinueBoardSidecar` is blind and racy. Instead, inside `ContinueBoardSidecar`'s actor closure (`board_sidecar.go:72-94`, before `continueBoardSidecar` / `sendPersistent` per `(7897)`), synchronously check two conditions for token-bound MCP-namespace backends:
  1. **Post-attach mismatch latch (`boardMCPNamespaceRotated`):** whenever `attachMCP` / `startProcess` attaches a Bearer token to an existing board-sidecar conversation that differs from its previously attached token in this daemon lifetime, or (per `(7900)`) the first in-daemon attach on a conversation with a non-empty `SessionID` mints a token other than the restored `rec.MCPToken`, latch `boardMCPNamespaceRotated = true` (closes concurrent recovery/restart races, non-dispatch wakes and check-to-start races on subsequent turns). A rejoined conversation left with `c.mcpStale` is likewise rotation-prone.
  2. **Predicted wake-time rotation:** when `c.proc == nil`, the executor has prior conversation history (either already attached a token in an earlier turn, or was restored from persisted disk state with an existing session/history — never firing on a brand-new freshly admitted executor before its first turn), AND the runner cannot predictably reuse the exact same Bearer token + host identity tuple on wake (`!canReuseMCPTokenLocked`).
  When either condition holds, `ContinueBoardSidecar` refuses continuation *before* enqueueing/persisting the dispatch and returns a dedicated sentinel error (`wsagent.ErrBoardSidecarMCPNamespaceRotated`). Exact placement inside the closure is fixed by `(7897)`; the prior-history predicate by `(7898)`.
  - *Rejected:* comparing an admission-time token snapshot in `whiteboard_execute.go:523` before `ContinueBoardSidecar` (absent token when idle; misses async post-return `attachMCP`); forcing synchronous process startup inside `ContinueBoardSidecar` (blocks actor loop on spawn latency); unconditionally replacing every idle-stopped executor even when #320 retains the token (wastes warm AGY executors).

- **(7891) [technical] Reuse the existing `ReserveBoardSidecarReplacement` -> `AgentSpawnPlaybook` -> `Admit` -> `BindBoardSidecarPrompt` CAS -> `RetireBoardSidecar` path on `ErrBoardSidecarMCPNamespaceRotated`.**
  When `ContinueBoardSidecar` (`whiteboard_execute.go:545`; today only `ErrBoardSidecarUnavailable` falls through at `:546-548`) returns `ErrBoardSidecarMCPNamespaceRotated`, `whiteboard.execute` enters the exact same automatic replacement path used for prompt-digest mismatches (`whiteboard_execute.go:523-644`: `ReserveBoardSidecarReplacement` at `:524-536` with its `release` deferred through spawn, binding CAS and retirement; `AgentSpawnPlaybook` at `:626-628`; `Admit` -> `BindBoardSidecarPrompt` at `:565-611`; failed-admission rollback at `:629-636`; post-spawn `RetireBoardSidecar` at `:640-645`), spawning a fresh executor with clean conversation history matching its active tool prefix and retiring the stale predecessor. Bound automatic rotation-triggered replacement to at most once per `whiteboard.execute` call so a freshly spawned replacement cannot loop. Grounded fact: `dispatchBoardExecution` (`whiteboard_execute.go:468`) is straight-line with a single `AgentSpawnPlaybook` call and the fresh executor receives its prompt through spawn, not `ContinueBoardSidecar`, so the bound holds structurally; the test pins it (no retry loop is added).
  - *Rejected:* retrying the same poisoned executor after a tool-list refresh (`server.go:570-579` advertises no `tools.listChanged` capability and `internal/mcp` has no `tools/list_changed` hook and AGY conversation history retains stale prefixes); failing the call and forcing leads to issue manual `replace_executor: true` on a deterministic daemon-detectable condition.

- **(7892) [technical] Gate rotation detection by a backend capability predicate (`TokenBoundMCPNamespace` or equivalent backend policy flag: `true` for AGY, `false` for Claude and Codex).**
  Claude uses fixed `mcp__ws__` (`agents-plugin-tool/internal/wsagent/claude.go:242,249`) and Codex uses fixed `mcp_servers.ws` (`agents-plugin-tool/internal/wsagent/codex.go:437-460,504-516`); neither hashes the Bearer token into model-facing tool names. Grounded seam: per-backend runtime-only flags live on `LifecyclePolicy` (`agents-plugin-tool/internal/wsagent/backend_policy.go:144`), carried by `BackendRegistration.Lifecycle` (`registration.go:30,139`) and read as `r.opts.Backends[rec.Backend].Lifecycle.<Flag>`; AGY registers its block at `agy.go:98`, Claude `claude.go:46`, Codex `codex.go:55`, Pi RPC `pirpc.go:223` (zero value = false). `WorkerHTTPMCP` is `true` for all four backends, so it cannot serve as this predicate. No `TokenBoundMCPNamespace`/`MCPNamespace` symbol exists yet (empty search). Sibling #320 `(6659)` declares its AGY-only retention capability in the same catalog, and `TestCommonCodeHasNoHarnessNameBranch` (`harness_name_scan_test.go:616`) guards against harness-name branches in common code. Only AGY's multiplexer exhibits token-bound tool prefixes. Gating via backend policy avoids unnecessary cold executor respawns on Claude/Codex across idle-stops and daemon restarts while keeping the seam extensible for any future harness with token-bound tool prefixes.
  - *Rejected:* applying rotation replacement unconditionally across all harnesses (wasteful cold respawns on Claude/Codex); scattering hardcoded `"agy"` string comparisons across `board_sidecar.go` and `whiteboard_execute.go`.

- **(7893) [technical] Treat a daemon-restarted persisted executor with `c.proc == nil` and prior history as rotation-prone (replace on first use after restart on token-bound backends), while preserving executors that rejoined a live holder.**
  Across a daemon restart, in-memory `mcpTokens` is wiped and idle-stopped executors have `Record.MCPToken == ""`, whereas their persisted AGY conversation history predates the restart. Treating `c.proc == nil` + persisted prior history + no reusable token as `ErrBoardSidecarMCPNamespaceRotated` prevents first-turn `unknown tool` failures after daemon reloads/restarts (at most one fresh executor spawn per restart). Conversely, an executor that rejoined a live external holder via `restoreWorkerMCP` (`agents-plugin-tool/internal/wsagent/worker_rejoin.go:30-86`, reattaching the saved `rec.MCPToken` at `:50`) keeps `c.proc != nil` with its restored token and is reused without replacement.
  - *Rejected:* treating an unknown post-restart in-memory token as "no mismatch" (leaves the daemon-restart trigger broken even after #320 lands).

- **(7894) [announced] Compatibility tier is T0 (transparent, zero on-disk/wire/MCP/config schema changes; no compatibility row required).**
  All rotation state (`lastAttachedMCPToken`, `boardMCPNamespaceRotated`, `canReuseMCPTokenLocked`) lives strictly in memory on `wsagent.conv` / `Runner`. `Record` persistence (board-sidecar fields at `agents-plugin-tool/internal/wsagent/record.go:120-134`, MCP fields at `:387-412`), `whiteboard.execute` tool arguments/responses, and config manifests are untouched. Replacement writes only the already-shipped `board_sidecar_key` and `board_sidecar_prompt_digest` fields via `BindBoardSidecarPrompt`. Older binaries read the replaced binding identically. Compatibility Row 92 stays free.
  - *Rejected:* persisting an MCP generation counter in `Record` (unnecessary cross-version surface; in-memory tracking + `(7893)` restart replacement solves the restart case with zero schema risk).

- **(7895) [technical] Decouple cleanly from #320 landing order via a single runner token-reuse eligibility helper.**
  When #320 (`261223-bug-agy-mux-worker-recycle-mcp-token-stability`) is landed, `canReuseMCPTokenLocked` delegates to #320's retained-token eligibility check (same-daemon idle-stop with a parked retained candidate whose URL/static hello key matches -> `true` for warm reuse; daemon restart or no parked candidate -> `false` for clean replacement). Its synchronous scope is limited by `(7901)`. If #441 lands before #320, `canReuseMCPTokenLocked` returns `false` when no retained token exists (preventing pre-#320 `unknown tool` failures via safe replacement) and requires no contract rewrite when #320 lands.

- **(7896) [technical] Verification and test-wait compliance.**
  Add deterministic unit/integration tests in `internal/wsagent/` and `internal/mcp/` covering all ten behavioral cases below without wall-clock sleeps (`ai-docs/manuals/testing.md`, `TestTestwaitRatchet` at `agents-plugin-tool/internal/wstestutil/testwait_guard_test.go:98`, `TestWindowsTestStaticGuards` at `agents-plugin-tool/internal/wstestutil/wstestutil_test.go:206`). Preserve `GOCACHE` and `GOMODCACHE` when isolating `HOME`/`XDG`, and pass `-timeout 45m` when running full `internal/wsagent` or `internal/mcp` `-race` suites.

- **(7897) [technical, auto-confirmed from fact-population decision gap] Place the namespace-rotation refusal at the head of `ContinueBoardSidecar`'s `c.do` closure, after the existing closed/retired `check(rec, true)` and `boardSidecarBusy` conflict (`board_sidecar.go:78-86`) and before `c.continueBoardSidecar` (call at `:87-88`, body `:96-119`).**
  `continueBoardSidecar` may run the existing routing/quota `rotateBoardSidecar` (`:106`) and `deliveryAdmission` (`:112`) before `sendPersistent` (`:115`), so a refusal placed only immediately before `sendPersistent` would follow those side effects; the head placement returns the sentinel before any routing rotation, delivery admission, enqueue or record write, and keeps busy/closed executors on their existing error paths. The existing `rotateBoardSidecar`/`awaitRotation`/`afterRotation` names refer to routing/quota rotation and are unrelated to MCP namespace rotation; new identifiers keep the `MCPNamespace` qualifier.
  - *Rejected:* refusing between `rotateBoardSidecar` and `sendPersistent` (would rotate a predecessor's routing target and then abandon it).

- **(7898) [technical, auto-confirmed from fact-population decision gap] Derive "prior conversation history" from existing state only: an in-daemon previously attached MCP token for the conversation OR a non-empty persisted `Record.SessionID` (`record.go:72-74`, "the backend session the next process resumes; empty until the first process reported one").**
  `Record` has no turn-count/history-length field (grounded search); `SessionID` is exactly the persisted signal that the next AGY start resumes an existing conversation whose history may contain the old prefix, while a freshly admitted executor has an empty `SessionID` before its first process reports one. This keeps strict T0.
  - *Rejected:* adding a persisted turn counter or MCP generation to `Record` (T0 violation per `(7894)`); using `LastTurnStartedAt` (`record.go:385`, a HUD recency stamp that does not prove a resumable backend session).

- **(7899) [technical, auto-confirmed from design autonomous finding] Narrow the gate to conversations that actually run under the shared AGY multiplexer: the `(7892)` backend flag AND multiplexer evidence for the conversation (its next process is shard-eligible, or its last in-daemon process ran sharded).**
  Sharding is decided per process at runtime: `agyShardEligible` (`agents-plugin-tool/internal/wsagent/agy_shard.go:33-39`) requires `spec.Holder.shardEnabled`, read from `agy.acp_multiplexer` (`agy_watchdog.go:178`, `c.shardEnabled = readBool(wsconfig.ItemAgyACPMultiplexer, false)`), which still ships default false. A non-sharded AGY executor gets its own `agy acp` process that exits at idle-stop, so its MCP registration starts fresh under the fixed `ws` name; #320 places the token dedup inside the shared process and excludes non-sharded workers from retention (`(6659)`), so a flag-only gate would cold-replace every non-sharded AGY executor after each 10s idle-stop. Read the multiplexer evidence through a backend-neutral conv/backend predicate, not a harness-name branch. A multiplexer on/off change between two in-daemon processes of the same conversation (prefix `ws` <-> `ws_<8hex>`) is rotation-prone. Uncertainty: the fresh-process behaviour of a non-multiplexed `agy acp` is inferred from #320's probe analysis, not re-probed; `#375` remains the backstop.
  - *Rejected:* gating on the static backend flag alone (replaces long-lived executors on the default configuration).

- **(7900) [technical, auto-confirmed from design autonomous finding] Anchor the latch baseline on resumed history, not only on an earlier in-daemon token.**
  After a daemon restart an idle executor with a non-empty `SessionID` can be woken by mail, a held-question answer or recovery rather than a dispatch; it then attaches a fresh token while resuming history carrying the old prefix, with no earlier in-daemon token to compare, and the next dispatch would see `c.proc != nil`. Therefore also latch when the first in-daemon attach on a conversation with a non-empty `SessionID` mints a token other than the restored `rec.MCPToken`. When `restoreWorkerMCP` cannot restore the token (`worker_rejoin.go:39-48`, sets `c.mcpStale = true` at `:70`) the process keeps `c.proc != nil` and defers to an idle restart; on gated conversations treat `c.mcpStale` as rotation-prone.

- **(7901) [technical, auto-confirmed from design autonomous finding] `canReuseMCPTokenLocked` checks only what is knowable before start.**
  Under #320 `(6657)=A` a retained entry is only a parked candidate before start; the physical-host tuple is verified after `startChild`, asynchronously after `ContinueBoardSidecar` returns. The synchronous helper therefore checks parked-candidate existence and static-key match only. Accepted residual: a shard host replaced while idle lets one turn run against the stale prefix; the `(7890)` latch replaces on the following dispatch and `#375` surfaces the failed turn.

- **(7902) [technical, auto-confirmed from design advisory] Diagnostics and failure behaviour.**
  Emit one daemon log line per rotation-driven replacement distinguishing the trigger (for example `agent %s: whiteboard executor MCP namespace rotated (latched|predicted|stale); replacing`), so rotation replacements are distinguishable from digest-driven ones without any response field (T0). If the replacement spawn fails, keep the existing fail-closed behaviour: return the error, leave the predecessor bound and latched, and let the next call retry replacement. Accepted cost: one cold respawn per idle wake on sharded AGY until #320 lands.

- **(7903) [technical, auto-confirmed from design autonomous finding] Sequence against #320's in-flight implementation.**
  #320 has an active implementation branch (`impl/develop/avoid-usher-macaw`) rewriting the same seams (`runner_process.go` worker attach, `attachMCP`/`voidMCPLocked`, `LifecyclePolicy`). If #320 lands first, rebase onto it and bind `canReuseMCPTokenLocked` to its real parked-candidate API; if #441 lands first, `canReuseMCPTokenLocked` returns `false` per `(7895)` and #320 rewires it.

- **(7904) [technical, auto-confirmed from design autonomous finding] Source of `(7899)` multiplexer evidence when the conversation has no process in this daemon.**
  `c.shardEnabled` is set only by `loadModelWait` at process start (`agents-plugin-tool/internal/wsagent/agy_watchdog.go:109-112,178`; callers `runner_process.go:352`, `runner_lead_start.go:100`, `harness_switch.go:636`) and is false by zero value, so after a daemon restart an idle executor has no in-daemon mode. Use the in-daemon last-process mode when present; otherwise resolve `agy.acp_multiplexer` through the same config resolver `loadModelWait` uses, only on the narrow cold branch (`c.proc == nil`, non-empty `SessionID`, no in-daemon mode yet), and cache the result on the conversation so it is read at most once per conversation per daemon lifetime (respecting Prior Decision `(6211)`, no added hot-path disk operations). The host-only `agyShardEligible` inputs (`Ephemeral`, `Holder.id`, `http2Capture`, `agy_shard.go:33-39`) are approximated by the config bit; board executors are non-ephemeral persistent workers.
  - *Rejected:* reading only `c.shardEnabled`/last mode (silently skips the `(7893)` restart case); resolving config on every dispatch (hot-path config read).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- **Sequencing:** Implement serially after concurrent whiteboard tickets `261225-bug-whiteboard-held-question-leak-and-patch-preservation` and `261225-bug-whiteboard-executor-playbook-read-split-under-host-cap` (#376) to avoid `whiteboard_execute.go` merge conflicts, and sequence against #320 (`261223-bug-agy-mux-worker-recycle-mcp-token-stability`) per `(7903)`.
- **Strict T0:** Do not add persisted `Record` fields, MCP tool parameters, response fields, or config keys.
- **Preserve existing replacement semantics:** Keep explicit `replace_executor: true` drain/replace (`whiteboard_execute.go:441-466,509`), prompt-digest auto-respawn (`:523-530`), rollback on failed admission (`:629-636`), and `#375` zero-commit failure detection (`zeroCommitFailureLocked`, `whiteboard_execute_result.go:210-223`, guidance at `:216-220`) intact.
- **No harness-name branches:** Gate only through the backend `LifecyclePolicy` flag from `(7892)` combined with the backend-neutral multiplexer predicate from `(7899)`; keep `TestCommonCodeHasNoHarnessNameBranch` (`agents-plugin-tool/internal/wsagent/harness_name_scan_test.go:616`) green.
- **No non-AGY churn:** Claude and Codex executors, and AGY executors not running under the shared multiplexer (`(7899)`), must not be replaced on idle-stop or daemon restart by this guard.

## Prior Decisions

- 261223-bug-agy-mux-worker-recycle-mcp-token-stability (2026-12-23, Decisions (6659)): "Declare an AGY-only retention capability in the existing backend/lifecycle catalog, default false for every other backend including Codex." — bearing: constrains
- 261223-bug-agy-mux-worker-recycle-mcp-token-stability (2026-12-23, Decisions (6652)=A): "Preserve the predecessor's strict exact-alias inbound contract and remove suffix stripping entirely" — bearing: supports
- 5dd9bcfc0e (2026-12-20, commit, 261220-feat-sidecar-prompt-digest-auto-respawn): "(6211) no added hot-path disk ops" — bearing: constrains
- 261223-feat-whiteboard-execute-replace-executor (2026-12-23, Rejected Alternatives): "Treating replace_executor: true as a general prompt-replacement shortcut is rejected because the confirmed contract limits it to stuck/poisoned/unrecoverable executor recovery." — bearing: supports
- c8b84e3768 (2026-12-17, commit): "Reserve fresh identities for unrecoverable children or a distinct usable quota target." — bearing: supports
- d04431cd2e (2026-12-23, commit): "the public predecessor releases its reservation at settlement before the runner samples turn generation" — bearing: constrains
- 60e42115ad (2026-12-25, commit, 261225-bug-whiteboard-execute-zero-commit-failure-detection): "Spine for 261225 Phase 1 (7670/7676/7679): wsagent.TurnResult.ToolFailures" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent board_sidecar.go, mcp_session.go, runner_process.go, backend_policy.go, agy.go, runner_conv.go plus agents-plugin-tool/internal/mcp/whiteboard_execute.go and tests in both packages |
| scope.surface | cross-module | wsagent sentinel consumed by mcp dispatchBoardExecution through the anonymous ContinueBoardSidecar interface assertion at whiteboard_execute.go:539-541 |
| scope.new_public_symbol | yes | wsagent.ErrBoardSidecarMCPNamespaceRotated and a new LifecyclePolicy bool field; absent today by empty search |
| scope.new_type_contract | no | no new types; runtime-only bool on existing LifecyclePolicy and in-memory conv/Runner state; Record, tool schema and config untouched per (7894) |
| scope.test_surface | existing | wsagent board_sidecar_*_test.go and mcp_session_test.go; mcp whiteboard_execute_replace_test.go and sibling whiteboard_execute_*_test.go; guards in internal/wstestutil |
| complexity.reuse_points | confirmed | ReserveBoardSidecarReplacement board_sidecar_replacement.go:169, AgentSpawnPlaybook, BindBoardSidecarPrompt board_sidecar_binding.go:45, RetireBoardSidecar board_sidecar_route.go:298, LifecyclePolicy backend_policy.go:144 |
| complexity.side_effect_risk | moderate | a wrong predicate either replaces warm AGY executors or still dispatches against stale prefixes; latch capture touches attachMCP on every worker start runner_process.go:579-581 |
| risk.correctness | moderate | async attachMCP after ContinueBoardSidecar returns; prior token must be captured before attachMCP voids it mcp_session.go:149-167; interplay with #320 retention not yet landed |
| risk.fit | moderate | must coexist with routing rotateBoardSidecar naming and #320 (6659) capability in the same LifecyclePolicy catalog; concurrent whiteboard_execute.go tickets |
| risk.test | moderate | unit tests need fake token-bound backend registration and attach sequencing without a real AGY multiplexer; unified wait criteria apply |
| risk.security_or_contract | low | strict T0 per (7894); replacement reuses existing CAS binding and predecessor retirement with no new authority |

## Phases

### Phase 1: Add token-bound MCP namespace rotation detection and automatic executor replacement

#### Goal
Prevent long-lived `whiteboard-executor` children on token-bound MCP-namespace backends (AGY) from executing turns against stale `_<8hex>` tool prefixes by detecting realized or imminent Bearer-token rotation inside `wsagent` and triggering `whiteboard.execute`'s existing automatic replacement path before dispatching intents.

#### Deliverables
1. **Backend policy capability (`internal/wsagent/`):**
   - Expose a backend policy flag (e.g., `TokenBoundMCPNamespace`) returning `true` for AGY and `false` for Claude and Codex (and any other fixed-prefix backend).
   - Combine it with per-conversation shared-multiplexer evidence per `(7899)` through a backend-neutral predicate (no harness-name branch), sourcing the evidence per `(7904)` when the conversation has no process in this daemon.
2. **In-memory rotation tracking & reuse prediction (`internal/wsagent/`):**
   - Track per-conversation in-memory MCP attachment state for board-sidecar children: initial/last attached token (or opaque attachment generation), last process multiplexer mode, and a `boardMCPNamespaceRotated` latch set whenever a subsequent `attachMCP` / `startProcess` attaches a different Bearer token to the same conversation, or the first in-daemon attach on a non-empty `SessionID` mints a token other than the restored `rec.MCPToken` (`(7900)`). Capture the prior token before `attachMCP` voids it.
   - Treat `c.mcpStale` on a gated conversation as rotation-prone (`(7900)`).
   - Distinguish a brand-new freshly admitted executor (no prior turn/history yet) from an executor with prior conversation history (prior attached token in this daemon lifetime, or non-empty persisted `Record.SessionID` per `(7898)`).
   - Provide a runner helper (`canReuseMCPTokenLocked`) checking whether a stopped child (`c.proc == nil`) has a parked retained candidate whose static key matches (delegating to #320's retained-token eligibility when #320 is present, else returning `false`; host-tuple verification stays post-start per `(7901)`).
   - Export sentinel error `wsagent.ErrBoardSidecarMCPNamespaceRotated`.
   - Inside `ContinueBoardSidecar`'s synchronous actor closure (`board_sidecar.go:72-94`; after the closed/retired check and busy conflict, before `c.continueBoardSidecar` per `(7897)`), when the conversation is gated (backend `TokenBoundMCPNamespace` plus multiplexer evidence per `(7899)`):
     - Return `ErrBoardSidecarMCPNamespaceRotated` (without enqueueing or persisting the dispatch) if `boardMCPNamespaceRotated` is latched OR `c.mcpStale` OR (`c.proc == nil` AND executor has prior history AND `!canReuseMCPTokenLocked`).
     - Otherwise proceed normally (running unrotated process `c.proc != nil`, rejoined live holder `c.proc != nil`, freshly admitted pre-first-turn executor, or idle-stopped executor whose retained token is eligible for reuse under #320).
3. **Automatic replacement wiring (`internal/mcp/whiteboard_execute.go`):**
   - At the `ContinueBoardSidecar` branch (`whiteboard_execute.go:538-549`, call at `:545`), detect `errors.Is(err, wsagent.ErrBoardSidecarMCPNamespaceRotated)` and route through the existing `ReserveBoardSidecarReplacement` -> `AgentSpawnPlaybook` -> `Admit` -> `BindBoardSidecarPrompt` CAS -> `RetireBoardSidecar` replacement path (reusing rollback at `:629-636`).
   - Enforce a single automatic rotation replacement bound per `whiteboard.execute` call so a newly spawned executor cannot loop.
   - Preserve explicit `replace_executor: true`, prompt-digest auto-respawn, and `#375` zero-commit failure handling unchanged.
   - Log the rotation trigger and keep fail-closed spawn-failure behaviour per `(7902)`.
4. **Tests (`internal/wsagent/` and `internal/mcp/`):**
   - AGY running unrotated executor (`c.proc != nil`) -> reused without replacement.
   - AGY idle-stopped executor without reusable retained token -> `ContinueBoardSidecar` returns `ErrBoardSidecarMCPNamespaceRotated` (no dispatch enqueued) -> `whiteboard.execute` replaces executor, retires predecessor, binds new executor, and succeeds.
   - AGY idle-stopped executor with valid reusable retained token (simulated or real #320 reuse predicate returning `true`) -> reused warmly without replacement.
   - AGY persisted executor after daemon restart (`c.proc == nil`, prior session/history, empty in-memory token) -> replaced cleanly on first `whiteboard.execute`.
   - AGY executor rejoined to live external holder (`c.proc != nil`, restored token) -> reused without replacement.
   - AGY mid-lifecycle token rotation latched (`boardMCPNamespaceRotated == true`) while process is running -> next `ContinueBoardSidecar` returns `ErrBoardSidecarMCPNamespaceRotated` -> replaced cleanly.
   - Claude and Codex executors across idle-stop and daemon restart -> never trigger `ErrBoardSidecarMCPNamespaceRotated`.
   - Freshly admitted AGY executor before its first turn (`c.proc == nil`, no prior history) and single-replace loop bound -> no spurious replacement loop.
   - Non-multiplexed AGY executor (`agy.acp_multiplexer` false) across idle-stop -> never replaced; multiplexer mode change between in-daemon processes -> rotation-prone (`(7899)`).
   - After restart, a non-dispatch wake (mail/held answer/recovery) of an executor with non-empty `SessionID` mints a fresh token -> latched -> next dispatch replaces; failed rejoin leaving `c.mcpStale` -> replaced (`(7900)`).

#### Verification
- Run all commands from `agents-plugin-tool/` (module root, `agents-plugin-tool/go.mod`). Name new tests under the `TestBoardSidecar`/`TestMCPToken` and `TestWhiteboardExecute` prefixes so the targeted patterns cover them (no `TestAGYRouter*` test exists today).
- Targeted `-race` runs:
  - `go test -race -count=1 ./internal/wsagent -run '^Test(BoardSidecar|MCPToken|AGYRouter)'`
  - `go test -race -count=1 ./internal/mcp -run '^TestWhiteboardExecute'`
- Static guards:
  - `go test -count=1 ./internal/wstestutil -run '^Test(TestwaitRatchet|WindowsTestStaticGuards)$'`
  - `go test -count=1 ./internal/wsagent -run '^TestCommonCodeHasNoHarnessNameBranch$'`
- Full-package `-race` verification before completion:
  - `go test -race -timeout 45m -count=1 ./internal/wsagent`
  - `go test -race -timeout 45m -count=1 ./internal/mcp`

### Result (e60368054d) - 2026-12-25

Landed on `impl/develop/flop-panic-okay` (`fd3f6f1d2e..e60368054d`, with develop `9d1cd2a2bb` merged in at `ce6835ad34` for #320; no rebase):
- `e6b60af7ce` spine:
  - Sentinel `ErrBoardSidecarMCPNamespaceRotated` and rotation triggers `latched|stale|predicted` (`internal/wsagent/board_sidecar_mcp_namespace.go`).
  - Refusal at the head of the `ContinueBoardSidecar` closure, after the closed/retired, busy and `check` steps and before routing rotation, admission, enqueue or any record write (`board_sidecar.go`).
  - Post-start attach latch in `runner_process.go`; restored attach in `worker_rejoin.go`.
  - `LifecyclePolicy.TokenBoundMCPNamespace`, set only for AGY.
  - Multiplexer gate through `agyConfigSource`/`readShardEnabled`, read once per conversation on the cold path.
  - `internal/mcp/whiteboard_execute.go` sends the sentinel into the existing Reserve -> spawn -> Admit/Bind CAS -> Retire replacement path, with at most one replacement per call. It fails closed on spawn failure and logs one line per replacement with its trigger.
- `806eb4389b` #320 binding:
  - `canReuseMCPTokenLocked(id, recorded)` mirrors `attachMCP`'s staging precondition on #320's retained parked candidate: same token, still registered, parked, binding, not staged, tupleOK/snapshotOK, not voided, `RetainIdleShardMCP`. An executor whose token #320 will reuse is therefore not refused.
  - A post-start host-tuple or static-key mismatch draws a fresh token. The attach latches it and the next call replaces the executor (the 7901 residual).
  - Namespace state moved from `conv` to `Runner.mcpNamespaces` (under `r.mu`, keyed by reply ID) so the latch survives idle eviction. It is purged at every `deadRefusals` purge site. Nothing persists (T0).
- Tests:
  - `74653fe39e` and `e60368054d`: `TestBoardSidecarMCPNamespace*`, including `RecycleReuse` (real #320 reuse, host mismatch, no candidate), `WorkerRestartLatches`, `SurvivesEvictionPurgedOnDrop` and `UnboundBackendsNeverRefused`.
  - `d64c354f41`: `TestWhiteboardExecuteMCPNamespace*` (replacement, single-replace bound, spawn failure, failed admission, reserve errors).
  - `6d2a0706ea`: AGY policy-table row.

Verification (at `e60368054d` unless noted):
- `go build ./...` and `go vet ./internal/wsagent ./internal/mcp`: clean.
- `go test -race -timeout 100m ./internal/wsagent` (local exec.locked): ok, 922.6s. Skipped two known hangs that pass in isolation: `TestWorkflowModeDurableRestartHoldsQueuedInputUntilStampPublish`, a test-side lock-order inversion; and `TestEphemeralCallLogT12*`.
- `go test -race -run '^(TestBoardSidecarMCPNamespace|TestAgyWorkerMCPRecycle|TestWorkerMCPRecycle)'`: ok.
- `go test -race -v -timeout 90m ./internal/mcp` (wsl-build): 3459 PASS, 0 DATA RACE, all 204 `TestWhiteboardExecute*` PASS. Two failures:
  - `TestSkillAuthoringRelocatedOutOfRsrc`: `ai-docs` is not synced to the remote; passes locally anchored.
  - `TestDocReturnShapePreservesExistingSurfaces`: known develop baseline defect in `daemon.ui` and the brief catalog, fixed on develop at `31dbc3ad0d`; #441 changes no return shape.
- `TestLiveAdmissionRefusedBeforeWriteCheck` panicked only on the remote lane when the sync was incomplete; it passes locally anchored with `-race`.
- `wstestutil` `^Test(TestwaitRatchet|WindowsTestStaticGuards)$`, `^TestCommonCodeHasNoHarnessNameBranch$` and `^TestBuiltinBackendPolicyTable$`: ok.

Review: FULL, four `:large` lenses (correctness, fit, test, performance) over `9d1cd2a2bb..e60368054d`. Round 1 was clean on every lens with no Critical or Important findings and no escalation; receipts are recorded at `e60368054d`. Minor items accepted as approximations:
- The multiplexer mode is judged from the last in-daemon process, so an Owner config flip can leave one stale turn.
- Self-compaction on a shared AGY executor latches, costing one cold respawn.
- The `canReuseMCPTokenLocked` and `attachMCP` predicates are duplicated.
- The eviction test does not actually park and unpark.
- The four non-`dropClosed` purge sites have no tests.

Decisions:
- `canReuseMCPTokenLocked` binds to #320's real parked-candidate state rather than a seam (7895/7903); the test seam `Runner.mcpTokenReuse` was removed.
- Namespace state lives on the Runner so idle eviction keeps the latch.
- Accepted residual (7901): rotation during or just before a dispatched turn on a live process, or a #320 post-start finalize mismatch, still fails that one turn; the latch replaces the executor on the next call (#375/#476/#488).
- #476 (per-intent `noop` status) is untouched.
