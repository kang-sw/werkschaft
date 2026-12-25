---
title: AGY 멀티플렉서 영속 워커 유휴 리사이클 시 MCP 토큰 고정 및 이중 해시 회전 수정 (#320)
blocked-by:
  - 261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on#phase1
related:
  261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on: Phase 1 same-host worker-recycle regression fix (unblocks Phase 2 supervised canary)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 52b378e8aabf2c80
sage-review-completeness-reviewed: 52b378e8aabf2c80
completed: 2026-12-25
---
# Fix AGY Multiplexer Persistent-Worker Idle-Recycle MCP Token Rotation and Double-Hash Suffix (`#320`)

## Background

Phase 1 of `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on` stabilized outbound sharded AGY MCP server names to a deterministic `ws_<8hex>` alias derived from `reply_id` (`agents-plugin-tool/internal/acpshard/router.go:158-179`). Hosted leads stay warm for `900s` (`agents-plugin-tool/internal/wsagent/profile.go:47-52,155-164`) and, per lead-reported historical observations, achieved zero hosted-lead tool-namespace rotations across Home Mac Canary #57 and Office PC Windows Canary #93. These are not independently rerunnable artifacts.

However, lead-reported historical live dogfooding on **both macOS (Home Canary #57 @ `bccca28f61ba`, persistent `whiteboard-executor` `id:sizeawningbruntcamper`) and Windows (Office Canary #93 @ `b37c6af347ab`, persistent `ops-runner` `id:manicureshopliftpaternalducking`)** revealed a deterministic double-hash rotation on persistent AGY workers after their `10s` idle-stop (`profile.go:47-52`):

1. On Turn 1, the worker receives `ws_a1a09b6a` (`hex(SHA-256("ws-acp-mcp-alias-v1:<reply_id>")[:4])`).
2. After `10s` idle, the virtual worker exits. Process exit (`runner_events_process.go:258-264`) calls `revokeToken` (`children.go:153-163`, calling `voidMCPLocked` at `mcp_session.go:466-476`) and `rec.forgetMCP()` (`mcp_session.go:953-959`), wiping the worker's MCP Bearer token.
3. On Turn 2, `acpshard/host.go:175-188` reuses the **same live physical `agy acp` process**, queues `session/close` (`router.go:883-890`), and `agents-plugin-tool/internal/wsagent/runner_process.go#L560-L564` calls `attachMCP(rec.ReplyID, "", ...)` which draws a **new** 32-byte random Bearer token (`mcp_session.go:127-148`) and sends `session/resume` (`acp_process.go:146-181,267-273`) with the same alias `ws_a1a09b6a`, same URL (`/mcp/session`), and a **different** Bearer token.
4. A lead-reported historical 5-cell live probe against `agy 1.6.1` (fresh `agy acp` per cell, fixed name `ws_deadbeef`) reported these results. Worker id:numbingappendixunmovablesemisweet ran the probe; /tmp/agy-320-probe/ artifacts have been cleaned up, so these observations are not independently verified:
   - **Cell 1 (fire-and-forget `session/close` + `session/resume` with NEW token T2, T1 revoked):** Turn 1 `ws_deadbeef` -> Turn 2 `ws_deadbeef_a9d79d8c`; T2 ran full `initialize`/`tools/list`, while the old T1 client stayed alive inside `agy acp` (`roots/list_changed -> 401`).
   - **Cell 2 (AWAIT `session/close` `{}` + `session/resume` with NEW token T2):** Turn 1 `ws_deadbeef` -> Turn 2 `ws_deadbeef_33c4dc42` (identical to Cell 1 — awaiting `session/close` does not deregister MCP servers).
   - **Cell 3 (AWAIT `session/close` + `session/resume` with SAME token T1 kept valid):** Turn 1 `ws_deadbeef` -> Turn 2 **`ws_deadbeef` (identical)**; **zero** new MCP `initialize`/`tools/list` HTTP requests on resume; direct `tools/call` 200 on T1.
   - **Cell 4 (AWAIT `session/close` + `session/resume` with `mcpServers: []`):** Turn 2 tool uncallable (`unknown tool call_mcp_tool`).
   - **Cell 5 (NO `session/close` + 2nd `session/new` with SAME name and SAME token T1):** Turn 2 **`ws_deadbeef` (identical)**; zero new MCP HTTP init/list; direct `tools/call` 200 on T1.
5. The lead infers from these observations that `agy 1.6.1` dedupes per-process MCP registrations by the full `(name + URL + Authorization)` tuple and never deregisters on `session/close`. Rotating the Bearer token on worker idle-stop forces AGY to append a rotating `_<8hex>` suffix on every turn (causing model-facing `unknown tool` failures on stale conversation-history prefixes), leaks orphaned MCP clients inside the shared `agy acp` process, and exposes the existing exact-alias boundary in `acpshard/router.go:265-295`: an extra hash remains in `mcp_ws_<suffix>_<tool>` and suffixed `ServerName` stays unchanged. Decision (6652)=A deliberately preserves that boundary so the lifecycle defect remains observable.
6. Phase 1's live recycle test (`acpshard/lead_live_test.go` / `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on.md:499-501`) closed the physical PID and resumed on a fresh PID, so same-host virtual-child recycle was never exercised.

Verified source boundaries (2026-12-23):
- Worker 10s and lead 900s idle timeouts are overridable defaults (agents-plugin-tool/internal/wsagent/profile.go#L47-L52, #L155-L164).
- revokeToken removes capability mappings r.tokens/r.tokenOf, then voids separate hosted MCP mappings and pending recovery (agents-plugin-tool/internal/wsagent/children.go#L153-L163). Process cleanup separately clears record capability and calls forgetMCP (runner_events_process.go#L258-L264); that also clears holder/access/toolset metadata (mcp_session.go#L953-L959).
- The live entry type is mcpToken, exposed through MCPSession. attachMCP voids the prior entry and creates fresh ready/void/connected channels. Started returns immediately if ready is closed (agents-plugin-tool/internal/wsagent/mcp_session.go#L136-L189).
- HTTP token resolution runs per request, but httpSession returns an existing token-keyed session without applying a replacement hello (agents-plugin-tool/internal/wsdashboard/proxy_http.go#L128-L152, #L244, #L297-L319). Closing void drops that session and cancels in-flight calls (#L384-L404).
- Dynamic file grants use a live closure (agents-plugin-tool/internal/wsagent/mcp_session.go#L264-L274); token-to-conversation binding at #L761-L781 alone does not prove all cached hello fields refresh. Eligible launches put a newly issued capability in EnvPiToken before attach (runner_process.go#L535-L545, #L563).
- Host reuse requires a live host with matching argv/env digests (agents-plugin-tool/internal/acpshard/host.go#L175-L188). Child close queues session/close (router.go#L883-L890). Host survival must be checked rather than inferred from a clean virtual exit.
- Router currently rewrites exact alias ServerName only in top-level args/rawInput. With names=true it rewrites the first nonempty name/title only, replacing the exact mcp_<alias>_ prefix and preserving the entire nonempty remainder; names=false skips tool names. Nested ServerName is untouched (agents-plugin-tool/internal/acpshard/router.go#L265-L295).
- Existing live recycle explicitly changed physical PIDs and endpoint (ai-docs/tickets/ready/261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on.md#L499-L505); its test is TestMuxLiveAliasRecycleHandoff (agents-plugin-tool/internal/acpshard/lead_live_test.go#L1127). This does not establish same-host worker token retention.

## Decisions

*(Technical/bug-fix scope settled under Owner's 2026-12-22 23:52 KST overnight low-risk autonomy directive within the already-agreed Phase 1 zero-rotation alias contract of `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on`.)*

- **(6650) [technical] Preserve resumable sharded persistent-worker MCP Bearer token across idle-stop restarts:**
  - Scope retention strictly to **idle-stop exits of resumable sharded persistent workers** (non-ephemeral, non-silent workers with a saved `SessionID` exiting cleanly due to idle-stop while their physical shard host stays live).
  - Split `r.tokens` capability-token revocation from hosted MCP entry voiding (`children.go:153-163`, `runner_events_process.go:258-264`) so idle-stop **always revokes the `r.tokens` capability token** on exit while preserving the conversation's hosted MCP Bearer token entry (and persisted `rec.MCPToken`/`rec.MCPURL`/`rec.MCPEnv`) solely for resumable idle-stop restarts.
  - Keep full terminal revocation (`voidMCPLocked` + `rec.forgetMCP()`) unchanged on every non-idle exit: explicit close/stop/kill, error/fatal exit, dead-binding cleanup (`dead_binding.go:53`), harness switch (`harness_switch.go:563`), rejoin teardown (`worker_rejoin.go:128,260`), or any change to URL / static MCP hello parameters (`EnvAllowedTools`, permission level, cwd).
  - Record-bound dynamic grants (`ws.agent.grant` / `ws.agent.revoke`) must remain immediately effective with a reused Bearer token. Live file/command grant closures (`mcp_session.go:264-274`) and conversation binding (`:761-781`) support this, but do not refresh cached static hello fields: require (6659) invalidation for changed non-live authority/policy, and (6658)=B admission while parked.
  - *Rejected:* Rotating per-host alias epochs (`ws_<hash(:r1)>`, `:r2` — still rotates the model-facing tool prefix every turn and leaks orphaned MCP clients inside `agy acp`); awaiting `session/close` alone (disproven by Probe Cell 2); omitting `mcpServers: []` on resume (disproven by Probe Cell 4); forcing a fresh physical `agy acp` process on every worker idle-stop (defeats multiplexing).
- **(6651) [technical] Reuse the live in-memory MCP entry in place on same-daemon idle-restart so `acp_process.go:185-199` `Connected` wait never hangs and AGY's live HTTP MCP session is never dropped:**
  - Probe Cell 3 proved that byte-identical `(name + URL + Authorization)` `session/resume` issues **zero** new MCP HTTP requests (`initialize`/`tools/list`) because AGY reuses its already-connected MCP client. Creating a fresh `mcpToken` entry would (a) call `voidMCPLocked`, dropping AGY's live proxy HTTP session (`wsdashboard/proxy_http.go:128-152,384-404`), and (b) create an unclosed `Connected` channel that hangs `acp_process.go:185-199` for `agyMCPConnectWait = 10s` (`agy.go:144-149`) and fails start.
  - Therefore, on same-daemon idle-restart of a resumable sharded worker, when the conversation's existing live in-memory `mcpToken` entry is still present and matches the current URL and static hello parameters (`EnvAllowedTools`, permission level, cwd, and env excluding only rotating `EnvPiToken`, per (6654)), reuse that live entry in place without closing its `void` channel and with its already-closed `Connected` channel intact.
  - If no matching live entry exists (or if URL or static hello parameters differ), void any prior entry, wipe stale state, and mint a fresh token cleanly as today — never reusing a stale hello across permission/allowlist/cwd changes.

- **(6653) [technical] Compatibility Tier: T0 transparent (`ai-docs/manuals/release-compatibility.md:62`) & strict scope boundary:**
  - **T0 transparent:** Zero persisted/wire schema or MCP tool/argument changes. New runtime-only, non-serialized callbacks/identity metadata are internal to the same binary. `Record.MCPToken`, `MCPURL`, `MCPEnv`, `MCPHolder` already exist as additive T0 fields (`agents-plugin-tool/internal/wsagent/record.go:361-383`), bearer token format remains 64-hex (`mcp_session.go:128-134`), and `session/new|resume` wire shapes (`acp_process.go:146-181,267-273`) are unchanged. Old binaries reading records or talking over existing wire shapes work normally.
  - **Out of scope:** Do **not** change `agy.acp_multiplexer` builtin default (`false`, tracked by `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on` Phase 2), do **not** alter non-sharded / ephemeral / silent worker revocation, and do **not** alter multi-reload core-holder lifecycle (`#324`).

- **(6654) [technical, auto-confirmed from populator decision gap] Compare immutable MCP inputs separately from the per-process capability credential:** Require the same endpoint URL, backend, cwd, permission, allowed tools, workflow mode, and complete MCP environment except `EnvPiToken`; endpoint and every other environment entry remain comparison inputs (with existing Windows environment-key semantics). Revoke the old `r.tokens` entry at idle-stop and mint a fresh capability on the next start. A rotating `EnvPiToken` alone must not rotate the hosted Bearer token.
  - Rejected: whole-env equality (forces rotation on every eligible restart); ignoring the entire environment (can reuse stale authority or configuration).
- **(6655) [technical, auto-confirmed from populator decision gap] Keep the existing HTTP MCP session and provide live forwarding credentials through its authenticated conversation binding:** Add a narrowly scoped, non-serialized in-process credential provider from the runner through the proxy into the cached MCP server. Each worker forwarding call obtains the currently valid capability/endpoint for that same bound conversation; while idle or after terminal revocation it returns no valid capability, and the old literal credential stays revoked. Do not fall back to an unrelated conversation or elevate a worker to the daemon's lead runner handle. Refresh persisted `MCPEnv` for the new process without mutating maps captured by an existing session. On matching reuse preserve the original ready/connected/void channels and original same-physical-host metadata; `Started` remains idempotent, rather than reopening ready or pretending a new hello reaches an already-cached server. Physical-host loss or a changed static input takes the existing fresh-attach path. Add cached-session regression coverage for forwarding, live file/command grants, authority narrowing, and terminal revocation.
  - Evidence: `cmd/ws-mcp/proxy.go:725-793` snapshots env and deliberately forwards token-bearing workers; `internal/mcp/worker_forward.go:23-38` reads that snapshot; `wsdashboard/proxy_http.go:303-307` reuses the cached server. Changing only `mcpToken.hello` cannot update it.
  - Rejected: reviving the old capability, mutating shared hello maps, granting the cached worker a lead runner handle, or dropping its HTTP session to refresh metadata.


- **(6657)=A [technical, lead-corrected 2026-12-23] Verify physical-host identity after startChild and before sending MCP credentials:** Expose the existing local `(coreGenID, tenantIncarnationID, physicalPID)` tuple through `holderhub` and worker adapters with zero Core IPC additions. Record that tuple on the live `mcpToken` after `startChild`. A pre-start retained entry is only a parked candidate under (6658)=B; finalize reuse versus fresh attachment after `startChild` returns and before `Started` / `p.open` sends MCP credentials to AGY. Reuse in place only if the full physical tuple and every static input under (6654)/(6659) match. If identity is missing, unprovable or mismatched, void the candidate, mint fresh Bearer/ready/Connected barriers, rebind FileWrites and persisted metadata, then invoke Started and p.open with the new credentials and tuple. Preserve normal fresh-start connection verification. A host death before/during open cannot silently substitute a different host: normal start/open failure revokes the selected token and the next launch repeats verification.
  - Evidence: `holderhub/core_shards.go:228-263` sends the existing ShardLaunch RPC and tracks authenticated tenant membership locally; `agy.go:296-322,340-370` computes shard selection, then startChild/HolderInfo, then Started and p.open; `acpshard/host.go:154-243` does not replace an exited/failed/closed host in the same tenant.
  - Rejected: a pre-attach in-memory reservation consumed inside Core (crosses a separate-process JSON RPC boundary and precedes shard selection); new cross-process reservation IPC (unneeded compatibility expansion); PID alone or an old closed Connected barrier as evidence of a replacement host's reachability.

- **(6659) [technical, auto-confirmed from design autonomous findings] Make retained-session eligibility and teardown explicit across the whole worker lifecycle:** Declare an AGY-only retention capability in the existing backend/lifecycle catalog, default false for every other backend including Codex. Capture the pre-clear process and physical-host tuple and pass clean-stop evidence into cleanup: idle_timeout, successful Close and holder StopError, released virtual HolderID, no active/failed turn, and neither closed nor quitting. Keep ordinary exit behavior for every failed predicate. Retire both RAM and persisted MCP state on finishClose, letGo, explicit stop, terminal/error cleanup and nil-process paths. Extend the static reuse key to every cached non-live policy field: cutover, nativeReadsRemoved, extChatAccess, convHistoryAccess, computerUseAccess, dashboardControlAccess, fileWrites Root/Cwd/Scratch/Authority and RouterExplore, in addition to (6654); only explicitly live closures/provider values are excluded. Add negative Codex/non-sharded/ephemeral/silent, failed-stop, host-replacement and parked-terminal tests.
  - Rejected: `isShardHolder()` alone (also admits default-ON Codex); deriving clean-stop after c.proc clears or before Close/holder errors are known; retaining cached authority across static policy changes.
- **(6660) [announced, auto-confirmed from design/completeness autonomous findings] Preserve the landed Phase 1 dependency and require real worker live-regression evidence:** Record `261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on#phase1` in blocked-by, because its alias implementation is the hard prerequisite and its Result/merge `eba8d59904` is already in this branch's ancestry. Place the mandatory real-runner/real-proxy live regression in `cmd/ws-mcp`, with exact invocation and zero-skip evidence. Shard-only fixed-token fixtures remain supporting coverage.
  - Citation: ticket-conventions Epic Tickets prerequisite rules, related ticket Phase 1 Result and Decision (6580)'s executed-pass rule; a cleaned-up historical probe or an env-gated skip cannot satisfy the lifecycle regression.

- **(6652)=A [policy, lead-confirmed 2026-12-23] Preserve the predecessor's strict exact-alias inbound contract and remove suffix stripping entirely:** Fix double-hash rotation at the MCP token lifecycle root. Keep `rewriteToolInputs` production behavior unchanged: exact routed alias ServerName becomes ws; ordinary exact `mcp_<alias>_` prefix translation preserves the entire tool remainder, so an unexpected extra hash remains visible to regression checks.
  - Rejected: superseding predecessor (6582), stripping any extra eight-hex segment, or accepting the ambiguous tool-name grammar.
  - **(6656) rejected/retired:** The dependent one-suffix parser refinement is no longer applicable.
- **(6658)=B [policy, lead-confirmed 2026-12-23] Fail closed for all new tools/call dispatch while a retained session is parked:** Gate local and forwarded tools through the same authenticated-conversation admission state before side effects. Protocol housekeeping may keep the HTTP session/client live (initialize, tools/list, ping and supported notifications), but cannot reopen tool authority. Restore tool dispatch only once the same conversation's next process is validly active on its verified physical host. Terminal voiding is final.
  - Make the admission/park boundary atomic: under a short synchronized admission transition, either admit a tool and register it in flight, or reject it without invoking a handler. Idle-stop requires no active turn and no admitted calls; defer parking until prior admitted calls finish. Mark the entry parked before stopping/clearing the worker process. Concurrent or late calls at/after that transition fail before any side effect, including calls while Close is still in progress. Clear the parked state only after tuple-verified restart activation; housekeeping never changes it.
  - Reject missing or mismatched conversation/incarnation bindings. Preserve existing cancellation/terminal teardown for admitted calls; no request can acquire fresh authority after terminal void.
  - Rejected: allowing idle-window local tools within the shared-host trust boundary or checking only r.tokens/forwarding.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)

- **Required Implementation Conventions manuals (read before editing):**
  - `ai-docs/manuals/ws-mcp.md`
  - `ai-docs/manuals/release-compatibility.md` (strictly T0 transparent)
  - `ai-docs/manuals/performance.md` (zero new resident processes; reuse existing live MCP entry without leaking HTTP sessions or goroutines)
  - `ai-docs/manuals/testing.md` (unified wait criteria: `wstestutil.Wait*`, no raw sleeps or positive-budget `WaitFor`, Windows static guards)
- **Security & lifecycle invariants:**
  - Idle-stop MUST still revoke `r.tokens` capability token (`children.go:153-163`).
  - Terminal worker close, kill, error exit, harness switch, dead-binding cleanup, and static hello/URL mismatch MUST still call `voidMCPLocked` + `rec.forgetMCP()`.
  - Dynamic `agent.grant` / `agent.revoke` updates MUST remain immediately effective on reused MCP tokens.
  - Do NOT flip `agy.acp_multiplexer` default (`false`) in this ticket.
  - New tools/call must fail closed while parked; supported protocol housekeeping cannot restore authority, per (6658)=B.
  - Preserve predecessor exact-alias production rewriting; no suffix-stripping fallback, per (6652)=A.
  - Do NOT add harness-name branches to common code (keep `TestCommonCodeHasNoHarnessNameBranch` green).

## Prior Decisions

- 261222-feat-v0561-agy-mcp-alias-stability-and-mux-default-on (2026-12-22, Decisions): "Phase 1: Implement and verify Boundary 4"; (6582) and the exact-derived-alias inbound invariant remain authoritative under (6652)=A — bearing: constrains
- 321ecccbab (2026-12-22, commit): "keep mcpAliasForChild and childState.mcpAlias." — bearing: constrains
- 5f68288746 (2026-12-22, commit): "real agy recycle into a fresh acpshard host resuming the same SessionID+reply_id with rotated endpoint/token" — bearing: supports
- 261214-feat-agy-acp-single-process-multiplexer (2026-12-15, commit): "Checked r.sessions[sid] before emitting session/close" — bearing: constrains
- b4891a53c7 (2026-12-17, commit): "Worker keys must match the token-bound conversation." — bearing: constrains
- 261117-feat-ws-harness-capability-catalog (2026-11-17, commit): "a token's first resolution waits for it" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent backend/lifecycle catalog, agy.go, holder.go/worker adapters, children.go, mcp_session.go, runner_events_process.go, runner_process.go, runner_finish_close.go; holderhub local physical-identity metadata; wsdashboard/proxy.go; cmd/ws-mcp/proxy.go and live test; mcp/worker_forward.go, server_dispatch.go and server options; acpshard/mux_test.go and host_test.go. Core IPC, wsholdergo/wsholder schemas and acpshard/router.go production behavior remain unchanged. |
| scope.surface | cross-module | wsagent bearer/parked admission lifecycle, wsdashboard HTTP proxy, mcp dispatch/forwarding, and post-start physical shard identity verification; acpshard inbound production rewrite unchanged. |
| scope.new_public_symbol | yes | Non-serialized runtime credential provider must cross wsagent, wsdashboard and mcp package boundaries; no MCP tool or wire addition. |
| scope.new_type_contract | yes | Post-startChild physical-host tuple verification under (6657)=A and internal cached-session credential provider under (6655); caller stays bound to the same authenticated conversation. |
| scope.test_surface | existing | agents-plugin-tool/internal/acpshard/mux_test.go, host_test.go, lead_live_test.go; wsagent tests; new cmd/ws-mcp/agy_worker_recycle_live_test.go plus proxy/forwarding tests |
| complexity.reuse_points | confirmed | attachMCP, revokeToken, rewriteToolInputs, live alias helpers |
| complexity.side_effect_risk | high | Retention affects live proxy sessions and in-flight requests |
| risk.correctness | high | Must distinguish idle stop from terminal exit after process pointer clears |
| risk.fit | moderate | Shared lifecycle edits must stay limited to resumable sharded persistent workers |
| risk.test | high | Probe artifacts removed; existing live recycle changes physical PID |
| risk.security_or_contract | high | Retention must honor capability revocation and permission changes |

## Phases

### Phase 1: Stabilize Sharded Worker MCP Token Across Idle-Stop Recycle and Preserve Exact-Alias Isolation

#### 1. Idle-Stop Token Retention & Safe Live-Entry Reuse (`internal/wsagent/` and worker launch/proxy adapters)

- Keep pre-start retained MCP state parked and fail closed. In the AGY backend, after `startChild` returns and exposes the actual physical PID and existing local Core/tenant identity through the worker adapter, finalize (6657)=A before calling `Started` or `p.open`. Match the tuple plus the complete static key, then either reuse the live entry or void/fresh-attach and rebind FileWrites/record metadata. Missing/unprovable identity always takes the fresh path. No new Core RPC fields or pre-attach reservation are required.

- Declare the AGY-only retention lifecycle capability and enforce all clean-stop and nil-process terminal cleanup predicates from (6659). Retire the existing unconditional coupling of capability revocation and hosted MCP voiding only for this explicitly eligible path; preserve the combined terminal helper elsewhere.
- Split capability-token revocation (`r.tokens`) from hosted MCP session voiding (`voidMCPLocked`) in `agents-plugin-tool/internal/wsagent/children.go` / `mcp_session.go` so callers can revoke the capability token on every process exit while conditionally retaining the hosted MCP entry only for resumable idle-stop exits of sharded persistent workers.
- Identify clean idle-stop exit of a resumable sharded persistent worker from the originating `stopProcess("idle_timeout")` call (`agents-plugin-tool/internal/wsagent/runner_conv.go#L1233-L1238`). `stopProcessEvidence` clears `c.proc` before calling `processEnded()` (`runner_events_process.go#L490-L516`); revocation at `#L258-L264` alone lacks stop-reason/process evidence (preserving full `voidMCPLocked` + `rec.forgetMCP()` on non-idle/error exits, terminal close/kill, non-sharded/ephemeral/silent workers, `dead_binding.go:53`, `harness_switch.go:563`, and `worker_rejoin.go:128,260`).
- At `runner_process.go#L560-L564`, carry any retained entry only as a parked candidate. After `AgyBackend.Start` has selected/launched the physical child, finalize reuse under (6657)=A by matching the actual physical tuple plus `URL` and static hello inputs (`EnvAllowedTools`, permission level, cwd, complete env excluding only `EnvPiToken` per (6654), and every cached non-live policy field per (6659)). When the tuple and static key match, reuse that live entry in place (preserving its open `void` channel, already-connected `Connected` state, and exact Bearer token string) so `acp_process.go:185-199` does not hang `10s` and AGY's live proxy HTTP session is not dropped. When it does not match (or on any static hello/URL change), void and mint a fresh token cleanly.
- Implement (6658)=B at the real HTTP/cached-server dispatch boundary: carry a non-serialized, authenticated conversation-bound admission guard into both local and forwarded tools/call handlers. Share a synchronized state/in-flight admission boundary with runner parking; a queued/late call rejected at or after park must never reach its handler. Add deterministic race tests that hold Close/restart barriers and prove no local fs/exec/git/tickets or forwarding side effects while protocol housekeeping keeps the same HTTP session alive.
- Implement (6655) across `internal/wsagent/mcp_session.go`, `internal/wsdashboard/proxy.go`, `cmd/ws-mcp/proxy.go`, and `internal/mcp/worker_forward.go` / server options: carry a non-serialized runtime credential provider into the existing cached MCP server, obtain current forwarding credentials per call, and keep the immutable hello/session snapshot and idempotent `Started` behavior. Retain ready/connected/void channels without reopening them. Refresh record `MCPEnv` with the new process capability, and retire the retained entry on terminal close even when `c.proc == nil`. Test the cached server, not only token resolution.

#### 2. Preserve the Strict Inbound Alias Boundary (`internal/acpshard/` tests only)

- Preserve predecessor (6582) and (6652)=A: do not edit `acpshard/router.go` production rewriting to recognize or strip extra suffixes.
- Add negative coverage proving suffixed/other-child ServerName values remain unchanged on permission and notification paths. For tool names, preserve the entire remainder under the existing exact `mcp_<alias>_` prefix translation: `mcp_<alias>_<8hex>_<tool>` remains `mcp_ws_<8hex>_<tool>`, never `mcp_ws_<tool>`. These tests deliberately expose an unexpected extra hash rather than normalizing it away.
- Keep malformed/near-miss aliases, nested payloads and other-child prefixes untouched; retain exact-alias positive cases and reused-host same-alias resume coverage.

#### 3. Unit & Live Regression Coverage

- Unit tests in `internal/wsagent/`:
  - Verify idle-stop of a resumable sharded persistent worker revokes `r.tokens` capability token, preserves the live MCP entry + Bearer token, reuses the exact token and already-closed `Connected` channel on Turn 2 restart without triggering `voidMCPLocked` or a `10s` wait, and enforces live `agent.grant`/`agent.revoke` updates on the reused token.
  - Verify terminal close, kill, non-idle error exit, harness switch, dead-binding cleanup, every cached static policy/env change, and nil-process finishClose/letGo/requestStop immediately void the MCP entry and wipe persisted MCP fields. A later permitted start uses fresh credentials/barriers. Cover AGY-only capability defaults (Codex and other workers excluded), Close/StopError/holder-release failures, post-startChild physical tuple match/mismatch/missing identity, credGen drain or host replacement while parked, and host death before/during open. Assert mismatched/missing identity selects fresh Bearer/ready/Connected and rebinds FileWrites/record metadata before Started/p.open; start/open failure fully revokes the selected entry.
- Unit tests in `internal/acpshard/mux_test.go` and `host_test.go`:
  - Add strict negative suffix rows for ServerName on both names=true and names=false paths, preserve the full extra-hash tool remainder under existing exact-prefix translation, and retain other-child/malformed/near-miss negative rows per (6652)=A.
  - Add reused-host same-alias resume coverage in `host_test.go`.
- Mandatory live same-host worker-recycle regression: add `TestAgyShardLiveWorkerIdleRecycleMCPTokenStability` in `cmd/ws-mcp/agy_worker_recycle_live_test.go` (same-package helper files may support it). Use the existing `WS_ACP_SHARD_LIVE_AGY`, `WS_ACP_SHARD_LIVE_SLOT` and `WS_ACP_SHARD_LIVE_LEADS` opt-in gates. The live test measures restart latency, so its file must require `//go:build timing` and the invocation must select `-tags timing`, as required by `ai-docs/manuals/testing.md` for elapsed-time measurements. Drive a real persistent worker through the wsagent runner and actual dashboard MCP route: no manually supplied fixed token and no direct shard-only simulation can satisfy this test. Observe actual runner idle-stop, old capability rejection, live entry/channel retention, Turn 2 attachment and forwarding from the already-cached MCP server.
  - Exercise Turn 1 -> worker idle-stop (`session/close` on live physical `agy acp` PID) -> Turn 2 `session/resume` on the **same physical PID** against the real MCP route: assert identical single-hash `ws_<8hex>` alias on Turn 1 and Turn 2 (zero `_<8hex>` suffix), zero second `initialize`/`tools/list` handshake on Turn 2, `tools/call` 200, start latency well under `10s`, and `canonicalChildSideErr` / `liveInboundAliasErr` clean.

#### Verification

From `agents-plugin-tool/`:

1. `go test -race ./internal/acpshard -count=1`
2. `go test -race ./internal/wsagent -run 'TestAgy|TestMCP|TestWorker|TestRejoin|TestGrant|TestCommonCodeHasNoHarnessNameBranch' -count=1`
3. Run focused cached-session/admission regression tests under `-race` in `internal/wsdashboard`, `internal/mcp`, and `cmd/ws-mcp`, covering (6655)/(6658) and zero side effects for idle local and forwarded calls.
4. `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' -count=1`
5. `go test ./cmd/ws-mcp -run '^$' -count=1`
6. Mandatory fresh live regression: provision an isolated disposable AGY account slot; set `AGY_BIN` to the resolved binary path and `DISPOSABLE_AGY_SLOT` to that slot directory, then run:

   ```sh
   WS_ACP_SHARD_LIVE_AGY="$AGY_BIN" WS_ACP_SHARD_LIVE_SLOT="$DISPOSABLE_AGY_SLOT" WS_ACP_SHARD_LIVE_LEADS=1 go test -race -tags timing ./cmd/ws-mcp -run '^TestAgyShardLiveWorkerIdleRecycleMCPTokenStability$' -count=1 -v
   ```

   Record test name, harness/version, physical PID, actual runner idle-stop/capability-revocation and cached-server forwarding evidence, exact alias, zero additional handshake, idle denial without side effects, successful active tools/call and start latency below 10s. Require executed PASS with zero skips: unavailable credentials/binary or a skip is pending verification, never a pass. Do not flip live host configuration toggles; the fixture explicitly selects its isolated shard backend.
7. Confirm `git diff --check` is clean and `agy.acp_multiplexer` builtin default remains `false`.

Run heavy race/live jobs through the project's standard locked execution/build lane. New positive waits use the unified test wait helpers; elapsed-time assertions/measurement must follow the timing-lane rule in the testing manual.

### Result (1d268a1bc7) - 2026-12-25

A clean idle stop now parks the persistent AGY shard worker's live MCP entry and bearer while revoking its holder capability. Restart checks the physical host identity and static policy, binds fresh credentials and admits cached calls only after open succeeds. Parked calls cannot perform local writes or forward requests. Terminal cleanup, host loss, incompatible policy and failed reuse retire the old entry. Integration through `35a05f121c` preserved terminal handling of labelled `superseded_core` stops (`397b04bcc5`, `cc3bdb4c8d`). Compatibility is T0 (scenario 87). The production router is unchanged and `agy.acp_multiplexer` remains false. The related supervised canary stays on hold.

#### Live regression and test corrections

- Run 1 exposed a split response on the physical wire. The probe now matches streamed text inside the measured session and turn. Run 2 crossed the cold AGY version discovery boundary. Learning the version enables exec cutover, a static policy change that requires rotation under (6659). A separate discovery worker now precedes the measured pair. The offline cold regression proves exactly one rotation followed by reuse (`2d00631415`).
- Run 3 at `2d00631415` reported a 24-byte inbound name or title as an extra hash. After matching the exact alias prefix, the checker tried the shorter `mcp_ws_` prefix and counted the alias's own eight hex digits again. The log did not preserve the raw spelling. Both dotted and sanitized 24-byte reproductions failed before the fix. The test-only range `2d00631415..1d268a1bc7` checks the most specific prefix and still rejects a 33-byte double hash, trailing hash, foreign alias and bare update leak.
- Under (7982)/(7984), permission requests may keep the exact own-alias tool name. A `Run ` title must match the same object's permission name or canonical update name, tool and delimiter. Neither display text nor a permission frame proves canonical child use. Evidence requires a `session/update` update with the active tool name, its no-name title fallback or a paired canonical blob. The fake exercises the real router and permission response. Bounded diagnostics compare both turns on both wires even after the first failure.

#### Step 6 evidence

The Owner ran `agy-320-step6-live-worker-recycle-race` revision `1798182087442` with the disposable slot and the Step 6 command. Home Discuss confirmed the outer receipt for `exec_handstand-acutely-backwater` (exit 0, 68.1 s). Before creating the log, the card used `set -euo pipefail` and required exact HEAD `1d268a1bc7eaadfee8da2cbcb55020371297129a` and empty `git status --porcelain` in this worktree. The retained log began at 08:32:18 UTC after the re-pin and ends with lock exit 0. The reflog at that time and the clean checkout before recording this Result independently matched the pinned SHA. The inner log contains test output only.

Verified `/tmp/ws-agy320-step6-20261225T083218Z.log` (Run 4) against the live assertions in `cmd/ws-mcp/agy_worker_recycle_live_test.go` at the pinned SHA.

- Lines 1–6 show AGY 1.6.4, cold discovery, measured PID 99588, one initialize/list handshake and HTTP 200 on the first tools/call.
- Lines 7–10 show live-entry retention, revoked capability 401, denied `fs.write` and `agent.list` with no side effects, 299 ms to resume and 337 ms to open, same PID and token, and fresh capability. Source lines 1933–1944 require holder release, physical `session/close` and unchanged binding/void channel before the park log. Lines 1995–2016 and 2039–2058 require the same session to resume and prompt, a new virtual holder and the retained entry.
- Lines 11–16 show the single alias `ws_9d7ae21f` on new and resume, one measured server, both measured cutovers enabled, no repeat initialize/list, one HTTP 200 tools/call and one request forwarded with the fresh capability. Lines 17–23 show both wires passing both turns with equal identities, zero foreign or extra hashes, and four then three canonical update names on the child.
- Lines 24–28 show exactly one `--- PASS: TestAgyShardLiveWorkerIdleRecycleMCPTokenStability` (56.61 s), package success (61.970 s), zero leaked direct children and lock success. The entire log has zero skips, failures, race reports, panics or warnings.

#### Other verification and review

- Builds, vet, command-package test compilation, static guards, race tests for shard/holder behavior and the cached-session regressions passed. Earlier broad runs needed retries after timeouts and macOS fork failures. MCP and dashboard coverage was aggregated across partitions and gap reruns. Three wsagent failures passed five isolated runs each. The old-mail residual failure also reproduced on `29068b82e0` (11/30). Four earlier compaction carryover warnings were recorded across two wsagent logs. There was no clean single-run full wsagent result.
- At `1d268a1bc7`, timing vet, both wait/static guards, 22 focused race tests and both timing race fakes together and individually passed with zero skips, warnings, races or leaked children. `git diff --check` passed. The production default remains false in `internal/wsagent/agy_watchdog.go` and `agy-config-manifest.json`.
- Independent large reviewers cleared all four lenses on `29068b82e0..fabc8d64b6` and `190b089d3d..2d00631415`. Correctness and test reviewers cleared `fabc8d64b6..190b089d3d` and `2d00631415..1d268a1bc7`. No Critical or Important findings remained. Both final reviewers noted that the first failure text can label a foreign single hash as extra. The verdict rejects it and the separate diagnostics identify it as foreign.
