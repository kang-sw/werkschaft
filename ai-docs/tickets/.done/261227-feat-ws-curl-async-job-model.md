---
title: ws/curl 대기-후-자동비동기 실행 모델 및 경량 작업 레지스트리 도입
related:
  261227-feat-recursive-parent-approval-and-curl-delegation: follow-up recursive parent approval broker and ws/curl secret delegation
  261224-feat-ws-curl-domain-auth-store-and-secret-modal: base ws/curl host transport, redaction, and HTTP auth store (supersedes child-refusal for unmanaged calls)
  261224-feat-session-curl-access-toggle-and-ws-curl: superseded per-session CurlAccess toggle
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: de45dda88f188253
sage-review-completeness-reviewed: de45dda88f188253
promoted: 2026-12-27
completed: 2026-12-27
---

# ws/curl Wait-Then-Auto-Async Execution Model and RAM Job Registry

## Background

`ws/curl` currently executes every HTTP(S) call synchronously inside the MCP RPC handler (`timeout_sec` defaults to 30s, max 300s; `ws/do` bounds calls by `RemainingBudget`) and restricts access to top-level leads with an opt-in per-session `CurlAccess` toggle (`mcp/curl.go:35-61`, `wsagent/curl_access.go:11-35`). Slow upstream requests hold the caller's tool turn and risk timing out, while writable subagents that already have daemon-side shell access to `curl` without the lead exec prompt (`wsagent/exec_seams.go#L151-L164`) are forced to bypass `ws/curl`.

Static architecture audit (`execjob/hosted*.go`, `mcp/curl.go`, `wsdashboard/curl_host.go`, `wsdashboard/curl_files.go`, `wsdashboard/http_auth.go`) established that `ws/curl` should land a lightweight RAM-only wait-then-auto-async job model, remove the per-session `CurlAccess` toggle, and open secret-free `ws/curl` to writable subagents first (keeping every HTTP auth secret slot refused for non-leads until `261227-feat-recursive-parent-approval-and-curl-delegation` lands).

## Decisions

- **(9836) Writable subagents only for `ws/curl`:** Expose `ws/curl` only to writable (`workdir-write` / `full`) subagents; keep `read-only` subagents denied (`execjob/readonly_policy.go:36-42,116-122` denies OS `curl` to `read-only` agents today, so opening `ws/curl` to `read-only` would create a new mutation/exfiltration channel).
  - *Rejected:* Opening `ws/curl` to `read-only` subagents (unrestricted or GET/HEAD-only) or keeping `ws/curl` lead-only (`(9836)` options `b` / `c` / `d`).
- **(9840) Writable-subagent network reach matches leads:** Block only the daemon's own loopback/unspecified-address port (`wsdashboard/curl_transport.go:44-72`, `curl_target.go:99-102`) and allow other loopback/RFC1918/LAN services for writable subagents, avoiding forced fallback to bash `curl`.
  - *Rejected:* Blocking loopback/RFC1918/cloud-metadata by default for writable subagents (`(9840)` option `b`).
- **(9841) Remove per-session `CurlAccess` toggle:** Remove the per-session HTTP access toggle (`Record.CurlAccess`, Session Controls UI toggle, and settings toggle endpoints) so writable agents always have `ws/curl` available without bypassing via bash `curl`, gating permissions solely on HTTP auth secret usage. Supersedes `.done/261224-feat-session-curl-access-toggle-and-ws-curl.md` and the unmanaged child-refusal rule in `.done/261224-feat-ws-curl-domain-auth-store-and-secret-modal.md:200`.
  - *Rejected:* Default-ON ancestor ceiling toggle or default-OFF inherited toggle (`(9841)` options `a` / `c`).
- **(9842) Split and land `ws/curl` async execution model first:** Keep `ws/curl` async execution separate from the recursive parent approval broker and land this ticket first as the prerequisite on `0.57.1` (`develop` only; `release/0.57.0` untouched).
  - *Rejected:* Bundling `ws/curl` async conversion and recursive parent approval into one monolithic ticket (`(9842)` options `b` / `c`).
- **Owner 2026-12-27 20:53 KST confirmation (Code Mode schema):** Additive output fields on `ws/curl` (for detached/running job state) are acceptable for `ws/do` Code Mode callers provided the generated TypeScript tool catalog reflects them accurately.
- **(9845) Default wait-then-auto-async behavior:** Use a 15s default synchronous wait window and 60s default request timeout (max 300s). Requests finishing within the sync wait window return the existing synchronous `curlToolResponse` JSON; slower requests auto-detach returning additive `state: "running"` and a job identifier, then wake the owning conversation via completion mail. Callers may override `wait_sec` or request immediate `async: true`.
  - *Rejected:* Keeping synchronous-only default (30s) requiring explicit opt-in for every slow call (`(9845)` option `b`).
- **(9846) Include toggle removal and secret-free writable-subagent access in this ticket:** Land `CurlAccess` toggle removal (`(9841)`) and secret-free writable-subagent `ws/curl` opening (`(9836)` / `(9840)`) in this ticket, while overriding slot visibility (`wsdashboard/http_auth.go:140-150`) so *every* HTTP auth slot — including `default-shared` slots such as the linked OpenRouter key (`wshttpauth/profile.go:32-42`) — is refused for non-leads until `261227-feat-recursive-parent-approval-and-curl-delegation` lands.
  - *Rejected:* Deferring toggle removal and subagent opening to Ticket 2 (`(9846)` option `b`).
- **(9848) Placement, sequencing, and compatibility tier:** Target `0.57.1` (`develop` only; `release/0.57.0` untouched), **T0 transparent** compatibility tier, prerequisite ticket `261227-feat-ws-curl-async-job-model` landing ahead of `261227-feat-recursive-parent-approval-and-curl-delegation`.
- **(9849) Lightweight RAM-only `ws/curl` job registry over `execjob.Hosted`:** Implement a dedicated RAM-only `ws/curl` job registry with structured JSON result/list/stop accessors, metadata-only completion wakeup mail, and no auto-retry on daemon restart.
  - *Rejected:* Extending `execjob.Hosted` (`~500-900` LoC across out-of-process `HostedHolders`, 4 KiB persisted tail leakage risk for newly issued response tokens, and JSON truncation via text-based `exec.tail`).

- **(9853) Writable child exposure follows (9836).** Keep the tools out of the read-only `ChildSafeWSTools` allowlist (`wsagent/builtin.go#L77-L83`, `mcp/permission_gate.go#L74-L84`). The common `AgentWSTools` list does not select by authority (`wsagent/builtin.go#L152-L174`), so discovery and dispatch still need the live checks.
- **(9854) Code Mode preserves the callable and the named job accessors.** The accepted additive schema and Phase 1 require `ws.curl(...)` alongside `ws.curl.result`, `ws.curl.list` and `ws.curl.stop`. The current binder rejects that shared prefix (`wsdo/run.go#L471-L515`).

- **(9855) Registry defaults.** Admit at most 2 active requests per conversation and 8 globally, including synchronous waits. Refuse excess work before network I/O. Retain at most 8 detached results per conversation and 32 globally for 5 minutes from completion notice acceptance or confirmed duplicate. Count and byte limits still apply during deferred delivery. Definitive owner teardown drops undeliverable results. Cap retained result bytes, including headers and metadata, at 16 MiB per conversation and 64 MiB globally. These limits leave room above the inline body budget for headers and JSON encoding. Evict expired results then the oldest terminal results in the affected scope. If one result alone exceeds the budget, treat it as evicted (`lost`) without truncating JSON. Never evict active requests. These defaults use the in-process concurrency scale in `wsagent/web_research_runner.go#L21-L23` and bound inline bodies to 8 MiB at the 256 KiB cap. Rejected: queuing excess work or extending retention on reads, which would keep inputs or results live beyond the admission or expiry boundary.
- **(9856) Job accessors.** Scope all lookups to the authenticated conversation. `result` and `stop` require `{curl_job_id: string}`. `list({})` returns `{jobs: [...]}` with metadata only (`curl_job_id`, `state`, available HTTP `status`, `bytes`, `duration_ms`). `result` returns the running envelope until settlement, then the retained curl response with the job ID and terminal state. `completed` includes HTTP error statuses, `failed` denotes a request error, `timed_out` a request deadline, and `stopped` cancellation. `stop` cancels active work and returns metadata for the resulting state without rewriting an already terminal result. Unknown, evicted, expired, restarted and foreign IDs return the same `lost` error and never trigger a retry. Rejected: distinguishing foreign IDs from missing IDs, which would reveal another conversation's jobs.
- **(9860) Detached work belongs to the conversation.** Keep a live-work hold through completion admission, following `wsagent/web_research_runner.go#L362-L388`. Rejected: releasing on RPC return, which lets idle stop and held reports race the job (`wsagent/agent_admission.go#L229-L240`, `wsagent/runner_events_process.go#L802-L806`).
- **(9861) T0 legacy request tolerance per (9848).** Accept and ignore the old Boolean `curl_access` in create and settings requests. Removing the name from the strict decoder would reject cached 0.57.0 forms (`wsagent/http.go#L1046-L1075`). The field carries no authority.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Target branch & compatibility:** `0.57.1` (`develop` only; zero changes to `release/0.57.0`). **T0 transparent** compatibility (`ai-docs/manuals/release-compatibility.md`): additive optional request arguments (`async`, `wait_sec`), additive response fields (`state`, job ID) on `curlToolResponse`, RAM-only job state (persisted `execjob` stores untouched), legacy request tolerance per (9861), and preserved `Record` JSON codec tolerance for any legacy `curl_access` field on existing persisted conversation records (`ws/curl` itself is unreleased as of `v0.56.2`).
- **Binding manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md` (bounded in-memory residency and per-conversation/global job and result caps)
  - `ai-docs/manuals/testing.md` (unified waits, no raw sleeps, Windows static guards)
  - `ai-docs/manuals/shipped-surface-boundary.md` (MCP tool docs, ambient hints, and output strings)
  - `ai-docs/manuals/wsflow-mirroring.md` (generated package/tool catalog manifests if updated)
  - `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/config-settings-ui.md` (removing Session Controls `CurlAccess` toggle UI and corresponding i18n/settings surface)
- **No secret or response-token persistence:** `ws/curl` intentionally excludes request arguments and response bodies from audit logs (`mcp/curl.go:99-100`). `RunCurl` masks injected credentials (`wsdashboard/curl_host.go:40-58`, `curl_response.go:36-64`), not newly issued tokens returned in response bodies. Detached results must remain strictly RAM-only (with bounded TTL/eviction), and completion notices/mails must carry sanitized metadata only (job ID, HTTP status, bytes, duration, error — never body, headers, URL query strings, or request args).
- **Non-lead secret fail-closed invariant:** Non-lead subagents must be refused *every* HTTP auth slot — overriding `sessionUsable` (`wsdashboard/http_auth.go:140-150`) so `default-shared` slots (including the synthesized linked OpenRouter slot at `wshttpauth/profile.go:32-42`) cannot bypass refusal before `261227-feat-recursive-parent-approval-and-curl-delegation` lands.
- **Revocation-safe detached authority & context lifetime:** Detached requests must not depend on the ended MCP RPC request `ctx` or stale per-call connection closures (`mcp/curl.go:47,53,176-180`; `wsdashboard/curl_files.go:176-191`). Use a daemon-owned cancelable context and re-validate conversation liveness, writable authority, and file-output/slot bindings on cancellation, publish (`wsfs/stream.go:46-51,89-112`), and completion.
- **Daemon replacement / drain safety:** Unlike out-of-process `exec` holders, an in-process HTTP request terminates with the daemon (`execjob/hosted_launch.go:588` drain-convert semantics do not apply). On daemon shutdown/drain, cancel or fail in-flight jobs cleanly and never auto-replay; after restart treat any prior job ID as unknown/lost so callers do not blindly re-send non-idempotent requests (e.g., `POST`).
- **Completion-time audit accounting:** Record completion-time audit metadata (final HTTP status, bytes, duration, managed provider usage/cost, error) rather than logging only `status: 0, ok: true` at detach time (`mcp/curl.go:139-146,186-188`).
- **Native harness sandbox disclosure:** At the `ws` exec layer, writable subagents already have daemon-side shell network (`execImmediate`), whereas some native harnesses (e.g., Codex `workspaceWrite` at `wsagent/codex.go:750-760,802-813`) may restrict native shell network; daemon-side `ws/curl` executes outside native harness network sandboxes. The external MCP proposal separately specifies default-deny for children (pending 261206-feat-werkschaft-mcp-proxy-ws-do-and-playbook-grants, lines 24–25).
- **Out of scope:** Recursive parent-chain approval bubbling, per-slot `delegable` metadata store/UI, and non-lead HTTP auth secret delegation belong to `261227-feat-recursive-parent-approval-and-curl-delegation`.

## Prior Art

- `execjob` wait-then-auto-async admission & notification pattern (`agents-plugin-tool/internal/execjob/hosted_launch.go:577-612`, `hosted_notice.go:30,107,134`): bounded sync wait window transitioning to background notification via `Sessions.Notify`, adapted to RAM-only in-process HTTP jobs without out-of-process `HostedHolders`.
- `ws/curl` host transport, file staging, atomic publish, and credential redaction (`agents-plugin-tool/internal/mcp/curl.go`, `wsdashboard/curl_host.go`, `wsdashboard/curl_files.go`, `wsdashboard/curl_response.go`, `wsfs/stream.go`).
- The in-process web research runner uses a wait window and holds liveness through completion admission (`wsagent/web_research_runner.go#L232-L253`, `wsagent/web_research_runner.go#L362-L388`). `agents-plugin-tool/cmd/ws-mcp/exec_hosted.go#L205-L225` forwards owner, generation, event ID and text to `Runner.AdmitCompletion`. Lifecycle hooks include `wsagent/exec_lifecycle.go#L789-L801`, `wsagent/stop_tree_ops.go#L245-L255` and `wsdashboard/daemon_runtime.go#L431-L440`.
- `ws/do` JSON parsing of `ws.curl` results (`agents-plugin-tool/internal/mcp/do_tool.go:910-913`) and `RemainingBudget` propagation (`mcp/curl.go:181-184`).
- The current curl-specific preview and audit paths check the exact tool name (`mcp/do_tool.go#L761-L776`, `mcp/do_tool.go#L868-L875`, `mcp/server_dispatch.go#L186-L190`). Explicit outer JavaScript returns over 16 KiB can spill (`wsdo/format.go#L16-L18`, `wsdo/format.go#L92-L96`). This is distinct from retaining the detached result in the registry.

## Prior Decisions

- 261226-bug-ws-mcp-pi-token-hardening-and-allowlist (2026-12-27, Result): "The shared ws/do sanitizer masks errors, previews, traces and spill diagnostics. Explicit JavaScript return values and their spill files stay exact (9557)." — bearing: constrains
- 8f6838eae6 (2026-12-26, commit): "Granted reuses curlAccessRecord(), a single-snapshot refactor of curlAccessRefusal, so a grant is reported only when every live curl gate admits the bound conversation" — bearing: constrains
- 380c0c3466 (2026-12-26, commit): "MCP replies are covered by masking HostedView at its source, so the formatters and the 80-rune list cut need no second mask." — bearing: supports
- 15c20ce712 (2026-12-24, commit): "Treat the new tool as T0 additive and retain ordinary Tier 2 Code Mode behavior." — bearing: constrains
- 65e5380c5c (2026-12-27, commit): "Owner (9842)=a split ws/curl async execution from recursive parent approval and directed landing ws/curl async first as prerequisite (blocked-by)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/mcp/curl.go, wsagent/curl_access.go, wsdashboard/http_auth.go, agents-plugin-tool/frontend/src/lib/session-controls-panel.ts |
| scope.surface | cross-module | MCP, ws/do, runner, dashboard transport and session controls |
| scope.new_public_symbol | yes | ws/curl.result, ws/curl.list and ws/curl.stop |
| scope.new_type_contract | yes | async and wait_sec inputs, state and curl_job_id on curlToolResponse, job accessors |
| scope.test_surface | existing | mcp/curl_test.go, wsdo/run_test.go, wsagent/curl_access_test.go, wsdashboard/curl_host_test.go, wsdashboard/new-session.test.js, session-controls-panel.test.ts |
| complexity.reuse_points | confirmed | RunCurl, Sessions.Notify, Runner.AdmitCompletion, wsfs/stream.go and sessionUsable |
| complexity.side_effect_risk | high | Detached requests can publish files and complete non-idempotent HTTP operations after RPC return |
| risk.correctness | high | Stop, completion, revocation, drain and eviction race with publish and notice delivery |
| risk.fit | high | wsdo/run.go#L471-L515 rejects a callable path reused as a namespace and the slot picker depends on the toggle |
| risk.test | high | Deadline, idle stop, wake, cancellation and authority races span direct calls, ws/do, runner and UI |
| risk.security_or_contract | high | Writable child access must exclude all managed slots and keep job bodies out of audit and notices |

## Phases

### Phase 1: RAM-Only Async `ws/curl` Job Registry, Accessors, Toggle Removal, and Writable-Subagent Access

- **RAM-only `ws/curl` job registry & wait-then-auto-async execution:**
  - Add a bounded RAM-only `ws/curl` job registry (per-conversation and global active/retained caps plus TTL eviction) running requests under a daemon-owned cancelable context with revocation-safe authority, liveness, file-publish, and slot re-checks.
  - Apply (9855) at admission and retention. Keep slot resolution before detach and separate from the send (`wsdashboard/curl_host.go#L82-L94`). Unusable slots return a refusal before a job ID is issued. This leaves the follow-up approval check on the submission path.
  - Count detached work in runner liveness per (9860) before returning `running`. Hold through notice acceptance or confirmed duplicate by `AdmitCompletion`, including deferred delivery. On graceful drain, send a sanitized failure notice for canceled jobs before delivery shuts down. Release the hold on terminal delivery or definitive owner teardown.
  - Add optional request arguments `async?: boolean` and `wait_sec?: number` (`wait_sec` defaults to `15`, bounded by `timeout_sec`; `timeout_sec` defaults to `60`, max `300`, still bounded by `ws/do` `RemainingBudget` for the sync wait window before detach).
  - Fast completions within the wait window return the existing synchronous `curlToolResponse` JSON (`status` remains the HTTP status code, additive `state: "completed"`).
  - Requests outliving the wait window (or launched with `async: true`) detach cleanly, returning additive `state: "running"` and a unique `curl_job_id` (preserving `curlToolResponse` JSON shape for `ws/do`), and deliver a sanitized metadata-only completion notice (`curl_job_id`, HTTP `status`, `bytes`, `duration_ms`, `output_path` if saved, `error` — zero body, headers, URL query, or request args) via `Sessions.Notify`.
  - Provide the structured JSON job accessors in (9856) (`ws/curl.result` returning intact `curlToolResponse` JSON up to the 256 KiB inline cap, `ws/curl.list` for active/recent conversation jobs, and `ws/curl.stop` canceling an in-flight request via `context.CancelFunc` with staged download cleanup).
  - Record completion-time audit events with final HTTP status, bytes, duration, usage, and error.
  - On explicit stop, conversation close/tree-stop, or daemon shutdown/drain, cancel in-flight jobs cleanly without leaving partial published files at `output_path` and never auto-replay across restarts.
  - Update MCP schemas, `mcp/toolsot/22_curl.d.ts`, generated tool catalog artifacts, and `ws/do` catalog entries. Check `mcp/server_schemas.go#L8`, `mcp/tools_generated.go`, `mcp/testdata/tools_golden.json` and `agents-plugin-wsflow/runtime.json#L137`. Account for (9854) in the Code Mode runtime as well as its catalog.
- **Remove `CurlAccess` toggle and open secret-free `ws/curl` to writable subagents:**
  - Remove the per-session `CurlAccess` toggle from New Session and live Session Controls, the operational create/settings toggle paths (retain input compatibility per (9861) at `wsagent/http.go#L239-L273`, `wsagent/http.go#L388-L416`, `wsagent/http.go#L595-L690`, `wsagent/http.go#L730-L761`, `wsagent/http.go#L852-L854`), live toggle checks (`wsagent/curl_access.go`, `mcp/curl.go:35-61`), and per-turn ambient text (`wsagent/curl_access.go:71-80` updated to reflect writable availability without per-session toggle); keep persisted `Record` decoding tolerant of legacy `curl_access` fields.
  - Trace the old toggle through `wsagent/record.go#L148-L149`, `runner_create_flow.go#L424-L438`, `runner_state.go#L382`, `support.go#L486-L487` and `mcp_session.go#L932`. Keep lead slot grants independent of the removed toggle. Current toggle dependencies include `agents-plugin-tool/frontend/src/lib/session-controls-{draft,live,panel}.ts` (draft lines 74, 228–229 and 315, live line 591, panel lines 644 and 731), `wsdashboard/assets/dashboard-new-session.js#L925-L927` and `wsdashboard/assets/rail.js#L106-L109`.
  - Expose `ws/curl` and its job accessors through `AgentWSTools` per (9853), `mcp/server_inventory.go#L39-L40`, `mcp/server_inventory.go#L433`, `mcp/server_inventory.go#L538`, `mcp/server_dispatch.go#L539` and `mcp/code_mode_catalog.go#L176`, `mcp/code_mode_catalog.go#L230`, `mcp/code_mode_catalog.go#L242-L246` for writable (`workdir-write` / `full`) hosted conversations (continuing to refuse `read-only`, companion, and web-research roles), keeping daemon-own-port-only network blocking (`(9840)`).
  - Override slot visibility in `wsdashboard/http_auth.go#L140-L166`, `wsdashboard/http_auth.go#L345-L365` (the current `sessionUsable` accepts `DefaultShared` without calling `Granted`) so non-lead conversations are refused *every* HTTP auth slot (both `default-shared` including OpenRouter and explicit slots) with a clear structured refusal until `261227-feat-recursive-parent-approval-and-curl-delegation` adds recursive approval.
- **Verification boundary:**
  - Go unit and integration tests (`-race`, unified waits per `ai-docs/manuals/testing.md`) covering: fast sync completion (<=15s), slow auto-detach (>15s / explicit `wait_sec` / `async: true`) + metadata-only completion mail + intact JSON `ws/curl.result` fetch (direct MCP and `ws/do` Code Mode), `ws/curl.list` & `ws/curl.stop` during dial/download with atomic temp cleanup, mid-flight authority/slot revocation, conversation close/tree-stop and daemon shutdown cancellation without replay, RAM eviction bounds, completion-time audit logging, and verification that completion mail and audit logs contain zero response bodies, headers, URL query params, or newly issued tokens.
  - Verify the callable and all three accessors coexist in one Code Mode surface (`wsdo/run_test.go`, `mcp/curl_test.go`), and that draft and live lead slot selection still work without the toggle (`session-controls-{draft,live,panel}.test.ts`).
  - End a child's turn during a detached transfer. Check idle stop, parent state and held reports through delivery deferred beyond the TTL and the full post-acceptance window absent cap eviction, and a single failure wake on graceful drain. Exercise both active limits, entry and byte eviction including large headers, and TTL with an injected clock, foreign and lost IDs, terminal `stop` races and HTTP versus transport errors.
  - Exercise cached create/settings bodies with both legacy boolean values and no permission change. Retire stale toggle assertions in `wsdashboard/new-session.test.js#L1264-L1392` while keeping the slot and trusted-event coverage aligned with 261213-chore-wire-pure-node-dashboard-tests-into-verify (line 154).
  - Access/security tests proving `read-only` subagents remain denied `ws/curl`, writable subagents succeed on secret-free requests (including non-daemon loopback/LAN while daemon own-port stays blocked), non-leads are refused all `default-shared` (incl. OpenRouter) and explicit slots, legacy `Record` files containing `curl_access` decode cleanly, and frontend/UI tests pass after removing the Session Controls `CurlAccess` toggle.

### Result (76ade968c9) - 2026-12-27

- Implemented the 0.57.1 change on `impl/develop/thus-ramp-smith`. Fast calls return the HTTP response. After 15 seconds by default, or immediately with `async: true` or `wait_sec: 0`, the runner returns a conversation-bound job ID. The request timeout defaults to 60 seconds and is capped at 300. Code Mode reserves up to two seconds of script time for the reply. Direct MCP and Code Mode expose `curl.result`, `curl.list` and `curl.stop` alongside the callable tool.
- The runner holds detached work through notice admission. Active limits are 2 per conversation and 8 globally. To bound undelivered mail, active jobs plus pending notices are limited to 8 and 64. Retention is 8 and 32 results, 16 and 64 MiB, for up to five minutes after acceptance or confirmed duplicate. Reads do not extend retention. Restart loses IDs without replay. Explicit job stop still produces one notice. Tree stop and definitive close withdraw wakes. Drain makes a final delivery attempt before teardown and logs any remaining delivery failure.
- The daemon pins credential and file bindings, rechecks live authority during transfer and at publication, and withholds inline data on revocation. A completed file publication wins over late cancellation. The runner records sanitized metadata on settlement. Response bodies stay in RAM unless explicitly saved or returned through the existing Code Mode return and spill path.
- Writable hosted subagents can use unmanaged HTTP outside their native shell network sandbox. Every managed slot, including shared and linked slots, remains exclusive to top-level leads. Read-only, companion and web research sessions remain denied. The `curl_slots` capability controls lead slot selection in New Session and live controls. Removed the access toggle across the server, dashboard and 11 locales.
- T0 under release compatibility scenario 130. Strict request decoders accept and ignore legacy Boolean `curl_access`. The record codec retains that unknown member across rewrites. No changes to `release/0.57.0`.

Verification on the integrated branch

- Native and Windows-targeted Go vet passed for six packages. The native Go build, schema generation check, package asset parity after refreshing the ignored runtime inventory, runtime capabilities comparison, catalog TypeScript, return shapes, tool briefs and golden checks passed.
- Targeted race tests passed 572 top-level cases (1,546 including subtests), with zero skips. The Linux runner and MCP runs passed 235 and 73. The local dashboard, command, Code Mode and locale runs passed 192, 23, 46 and 3. Required static guards passed without new wait baselines. No build or test warnings. The remote transport emitted two SSH key-exchange warnings.
- Built and checked 106 bundles. Typecheck and frontend contract passed. Node suites passed 2,775 cases and TypeScript tests passed 5,607. The three Playwright skips in each suite all passed in a separate 40-case headless run. Four dashboard browser-tag tests passed with zero skips. The New Session test caught 54 px of unwanted scroll at 1280×800. The collapsed slot picker now shares the remote profile row, restoring 0 px of scroll while the expanded picker spans the grid.
- End-to-end tests used an isolated daemon and real runner with local test servers. Managed usage accounting used a stand-in transport. Notice deferral used a migration fence. No live credentials or provider calls were used.
- Full independent review of `c00e5831ff..76ade968c9` recorded clean large-tier receipts for correctness, fit, tests and performance. No Critical or Important findings. The 14 minor observations include up to 10 seconds of stop cleanup even on a short script budget, a result hint on shutdown notices, no transfer-specific panic recovery, missing direct curl coverage in worktree deletion and dead-binding closure, and terminology or duplication in helpers, documentation and tests.
