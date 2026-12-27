---
title: 재귀적 부모 승인 위임 브로커 및 ws/curl 시크릿 위임 도입
blocked-by:
  - 261227-feat-ws-curl-async-job-model
related:
  261227-feat-ws-curl-async-job-model: prerequisite ws/curl async job substrate, toggle removal, and secret-free writable-subagent access
  261224-feat-ws-curl-domain-auth-store-and-secret-modal: supersedes child-refusal restriction for managed HTTP auth via recursive approval
  261224-feat-session-curl-access-toggle-and-ws-curl: superseded per-session CurlAccess toggle (removed in Ticket 1)
  261206-feat-werkschaft-mcp-proxy-ws-do-and-playbook-grants: note external MCP stays default-deny while ws/curl opens for writable subagents
  260905-bug-ws-pi-approval-relay-deadlocks-under-agent-wait: prior art for mid-wait deadlock race and direct waiter wakeup
  260924-feat-pi-agent-channel-approval-decisions: prior art for single-use binding and disconnect discard
  261224-feat-owner-approved-external-dir-write-grant: prior art for daemon-owned approval cards and Owner sentinel checks
  261226-bug-claude-worker-missing-approval-answerer: requires real-process approval coverage per backend
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 18caf3e02600940a
sage-review-completeness-reviewed: 18caf3e02600940a
promoted: 2026-12-27
completed: 2026-12-28
---

# Recursive Parent-Chain Approval Broker and ws/curl Secret Delegation

## Background

The checkout still requires an opted-in top-level lead (`agents-plugin-tool/internal/mcp/curl.go#L35-L61`). In the prerequisite state (pending 261227-feat-ws-curl-async-job-model), writable subagents can execute secret-free `ws/curl` requests (and async jobs) without a per-session toggle, while *every* HTTP auth secret slot remains refused for non-leads. Today no daemon mechanism allows an authorized ancestor *agent* to autonomously answer a child's permission request (`foldChildApproval` submits directly to the root at `wsagent/runner_approval_fold.go#L81-L110`, and a disallowed read-only exec program can return an `agent.grant` hint at `execjob/readonly_policy.go#L116-L122`).

This ticket introduces a generic recursive parent-chain approval broker core and wires `ws/curl` secret access as its first client: when a writable subagent calls `ws/curl` against a managed host/slot it does not hold, the broker routes an asynchronous, single-use, digest-bound approval request up the ancestor chain to the nearest eligible authorized ancestor (for slots explicitly marked `delegable`), or escalates directly to the human Owner when no eligible ancestor holds permission or the slot is non-delegable.

## Decisions

- **(9836) Writable subagents only for `ws/curl`:** Keep `read-only` subagents denied `ws/curl`; only writable (`workdir-write` / `full`) subagents may invoke `ws/curl` and trigger secret approval bubbling.
  - *Rejected:* Opening `ws/curl` to `read-only` subagents or keeping `ws/curl` lead-only (`(9836)` options `b` / `c` / `d`).
- **(9837) All slots ungranted for non-leads + per-slot `delegable` gate (default `false`):** Under the prerequisite's child-access rules, keep *every* HTTP auth slot — including `default-shared` slots such as the linked OpenRouter key (`wshttpauth/profile.go:32-42`) — ungranted by default for non-lead subagents (the current `sessionUsable` accepts `DefaultShared` unconditionally at `wsdashboard/http_auth.go#L140-L150`). Only slots explicitly marked `delegable` (default `false`) may be autonomously approved by an eligible ancestor holding that slot; non-delegable slots escalate directly to the human Owner.
  - *Rejected:* Allowing leads to re-delegate any held slot without a `delegable` flag, or letting `default-shared` slots bypass approval for subagents (`(9837)` options `b` / `c`).
- **(9838) Asynchronous approval + single-use request-digest binding:** Never hold a synchronous RPC tool call open waiting on an LLM ancestor turn. Default approvals are single-use and bound to an immutable request digest (slot ID, slot generation, HTTP method, normalized target URL including host, port, path and exact query, caller headers, and request/body/file digest) so a compromised child cannot pivot an approved slot to another method or endpoint.
  - *Rejected:* Synchronous blocking holds during approval or per-approval choice of standing grants in Phase 1 (`(9838)` options `b` / `c`).
- **(9839) Generic recursive approval broker core with `ws/curl` secrets as Client #1:** Build a reusable generic recursive parent-chain approval broker with `ws/curl` secret access as its first client; defer standing secret grants via `ws/agent.grant` and general visible-but-unauthorized tool exposure (`ws/do` static preflight bypass) to subsequent tickets.
  - *Rejected:* Monolithic all-tools-at-once visibility/preflight rewrite or a curl-only one-off mechanism (`(9839)` options `b` / `c`).
- **(9840) Writable-subagent network reach matches leads:** Keep daemon-own-port-only blocking established in `261227-feat-ws-curl-async-job-model` (`(9840)=a`).
- **(9841) Per-session `CurlAccess` toggle removed in Ticket 1 (`(9846)=a`):** Permissions are gated exclusively on HTTP auth secret slots rather than a per-session curl toggle.
- **(9842) Prerequisite sequencing:** Depend strictly on `261227-feat-ws-curl-async-job-model` (`blocked-by:`).
- **(9843) Synthesized OpenRouter slot opt-in `delegable`:** Keep the synthesized read-only linked OpenRouter slot non-delegable by default (`false`), while allowing the Owner to explicitly toggle `delegable` ON in HTTP auth settings.
  - *Rejected:* Permanently locking the linked OpenRouter slot non-delegable (`(9843)` option `b`).
- **(9846) Ticket 1/2 boundary:** Toggle removal and secret-free writable-subagent `ws/curl` opening land in Ticket 1 (`261227-feat-ws-curl-async-job-model`); this ticket focuses on the generic recursive approval broker, `delegable` side-store/UI, and `ws/curl` secret delegation.
  - *Rejected:* Deferring toggle removal and subagent opening into this ticket (`(9846)` option `b`).
- **(9847) Async `pending` + wake child to re-issue on approval:** Return structured async `pending` + `approval_id` on ungranted secret access, wake the child via `Deliver(..., SystemNotice: true)` upon approval, and let the child re-issue the exact `ws/curl` call (validated against the daemon-owned single-use digest on the normal call path).
  - *Rejected:* Buffering request and file bytes in RAM inside a suspended Ticket 1 async job for auto-execution on approval (adds file TOCTOU, RAM payload retention, close/tree-stop fences, and daemon-restart loss ambiguity; `(9847)` option `b`).
- **(9848) Placement, sequencing, and compatibility tier:** Target `0.57.1` (`develop` only; `release/0.57.0` untouched), **T0 transparent** compatibility tier, `blocked-by: [261227-feat-ws-curl-async-job-model]`.
- **(9850) Separate `delegable` metadata side-store (`T0`), timeout/waiter-wake deadlock handling, and pending-child idle guard:**
  - Persist per-slot `delegable` boolean in an additive side-store (`metadata.sqlite` table keyed by slot ID) rather than mutating `wshttpauth.Slot` (`wshttpauth/store.go:539,585-597` decodes sealed entries with `DisallowUnknownFields`, which would break `v0.57.0` binaries and cannot persist on the synthesized read-only OpenRouter slot at `wshttpauth/profile.go:30-42`).
  - Handle ancestor deadlocks without brittle snapshot inference: route to the nearest eligible ancestor, wake/detach a direct synchronous waiter only if one exists and targets the requesting child (`260905` pattern), and escalate upward to Owner on wake refusal, close, or bounded unanswered timeout.
  - Explicitly mark pending-approval children in daemon admission/status state (`wsagent/agent_admission.go:223-240`) so a child ending its turn while awaiting approval is not prematurely treated as idle/finished by its parent.
  - *Rejected:* Mutating sealed `wshttpauth.Slot` JSON (T3/T4 risk vs `v0.57.0`), snapshot-only blocked-ancestor heuristics, or leaving pending children unmarked (`(9850)`).

- **(9857) Denial and expiry.** Explicit ancestor or Owner denial is terminal. Owner-stage timeout expires the request. Clear the pending marker, invalidate the decision and wake a live requester with a system notice containing the approval ID and `denied` or `expired`. Deduplication covers pending requests. An explicit new call after denial must start a fresh approval even for the same digest. The broker never reopens a denied ID, retries automatically or transfers authority from a past decision. Rejected: escalating explicit denial, which would let the requester bypass a decision.
- **(9858) Broker bounds.** Use 8 open requests per child and 32 globally (`wsdashboard/http_auth_proposals.go#L34-L39`). Deduplicate before cap checks, refuse excess new requests, and set separate ancestor and Owner timeout constants, each initially 90 seconds (`wsagent/approval_fold.go#L15`). This lets the human response window change independently. Ancestor timeout escalates to Owner. An approved, unused retry expires after 90 seconds and stays within the caps until consumed or discarded. Expiry removes authorization and sends the live child one `expired` notice for the unused approval. Consumption cancels that expiry. Rejected: renewing deadlines on duplicate submission, which could retain a pending request indefinitely.
- **(9859) Pending precedes job creation per (9847).** The same `pending` response with `approval_id` applies to immediate async, wait overrides and default calls. No curl job, request payload retention or network send occurs before approval and exact reissue. An authorized retry enters Ticket 1's ordinary wait or detach path.
- **(9862) Bind the prepared logical request.** Verify the exact bytes used for sending, with stable multipart field and file metadata independent of the generated boundary (`wsdashboard/curl_body.go#L121-L151`, `wsdashboard/curl_body.go#L152-L215`). Rejected: hashing at URL resolution and reopening files for transmission, which admits a file swap.
- **(9863) Apply (9837) on metadata read errors.** Treat an unreadable delegation setting as non-delegable, surface a sanitized diagnostic and route to the Owner. An absent setting defaults to false. No failed read grants autonomous approval.

- **(9864) Recovery notice.** On the first resumed input of each recovered writable child, use the per-turn ambient path (`wsagent/ambient.go#L99-L124`) to state that any outstanding approval from the previous daemon is lost and denied. Keep the notice pending through failed sends and clear it only when an input carrying it is accepted, following passive receipts (`wsagent/runner_conv_kick_input.go#L572-L573`, lines 699–700). This conditional notice needs no list of affected children and initiates no turn. A child idle at the crash sees it only on a later wake. Rejected: persisting pending IDs to target notices, which would extend broker state beyond its RAM lifetime.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- **Target branch & compatibility:** `0.57.1` (`develop` only; zero changes to `release/0.57.0`). **T0 transparent** compatibility (`ai-docs/manuals/release-compatibility.md`): additive broker RPCs/events, RAM-only pending approval state (denied cleanly on daemon loss, matching `RootEscalationBroker`), and an additive `metadata.sqlite` side-store for `delegable` (never adding unknown JSON fields inside the `DisallowUnknownFields` `wshttpauth` sealed entry at `wshttpauth/store.go:539,585-597`).
- **Binding manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md` (per-child and global pending approval caps, de-duplication, bounded RAM)
  - `ai-docs/manuals/testing.md` (unified waits, real-process backend tests, Windows static guards)
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/wsflow-mirroring.md`
  - `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/live-ui-workflow.md`, `ai-docs/manuals/config-settings-ui.md` (HTTP auth settings `delegable` UI + all 11 locales)
- **Prompt-injection defense for LLM approvers:** Approval prompts delivered to an ancestor agent must present daemon-derived immutable facts separately (requesting child address/label, slot name and ID, HTTP method, normalized host/port/path, presence of query and headers with their values redacted, body/file byte size, request digest), explicitly fence any child-supplied justification text as untrusted data, and bind the approval strictly to the exact request digest + slot ID + slot generation (`wshttpauth/store.go:242-245`).
- **Security boundaries & anti-bypass invariants:**
  - `delegable` is strictly Owner-writable. Reject agent attempts at the proposal boundary. `wsdashboard/http_auth_recipe.go#L3-L17` lists agent inputs and `http_auth_proposals.go#L193-L197` constructs the `Slot` for `wshttpauth.ValidateProposal` at `policy.go#L534-L541`. Toggling does not require secret re-entry. `protectedChanged` at `store.go#L374-L378` and `httpAuthSameBinding` at `wsdashboard/http_auth.go#L314-L318` compare slot fields only. Revalidate side-store changes alongside the binding check to invalidate affected pending and pinned requests.
  - Refuse broker approval answers arriving over `daemon.curl` (same invariant as `slot_grant_owner_only` at `wsdashboard/daemon_curl_slot_grant.go:78-92`), and check an Owner sentinel first so an agent cannot forge an Owner approval (`261224-feat-owner-approved-external-dir-write-grant`).
  - Keep recursive broker state strictly separate from `execAnswers` / `recheckExecApprovals` (`wsagent/exec_seams.go:298-311`) so `execImmediate` for non-leads (`exec_seams.go:158-162`) never auto-approves broker requests.
  - Approval consumption must be single-use and daemon-state-backed (never trusting mail text on retry), re-checked across credential access, dial, and round trip (`wsdashboard/http_auth.go:339-366`, `curl_transport.go:96-98,180-183`) via the request-scoped `Granted` closure (`mcp/curl.go:175-180`), and discarded without replay on child exit, ancestor grant revocation (`wsagent/curl_grants.go#L185-L209`), slot deletion (`PurgeCurlSlot` at `wsagent/curl_grants.go#L232-L241`), or daemon restart.
  - Approval flood protection: enforce per-child and global open-request caps plus de-duplication of identical pending requests (matching `wsdashboard/http_auth_proposals.go:34-39,331-335`).
- **Non-hosted root fallback:** A detached root may lack a hosted record (`wsagent/agent_admission.go#L67-L80`, `wsagent/capability_grant.go#L84-L88`). A session page may be unavailable. Owner fallback must route to a session-independent dashboard approval/proposal queue (or fail closed cleanly when no Owner UI exists).
- **Out of scope (deferred per `(9839)=a`):** Standing secret grants via `ws/agent.grant` (including revocation cascade and T2 `capabilityGrant` evolution), intermediate non-lead persistent secret grants (Phase 1 routes eligible `delegable` approvals to the nearest authorized ancestor — in practice the root lead holding the slot grant — and otherwise escalates to Owner, while the broker's cycle-safe ancestor walk supports multi-hop once intermediate grants exist), and general visible-but-unauthorized tool exposure / `ws/do` preflight bypass for other tools.

## Prior Art

- `wsagent/capability_grant.go:121-138,560-568` (`grantAncestor` cycle-safe ancestry walk; `capabilityGrantNotice` via `Deliver(..., SystemNotice: true)`), `wsagent/agent_delivery.go:43-117`, `wsagent/runner_operations.go:322-343`, `wsagent/runner_conv_input.go:301-338`.
- `wsagent/approval_fold.go`, `wsagent/owner_grant_approval.go`, `wsagent/outside_write_approval.go` (daemon-owned Owner approval cards and sweep/withdrawal invariants; separate state from `execAnswers`).
- `wsdashboard/http_auth_proposals.go:34-39,331-335` (async `pending` + request ID, duplicate suppression, open-request bounds, mail outcome delivery).
- `.done/260905-bug-ws-pi-approval-relay-deadlocks-under-agent-wait.md` (mid-wait deadlock race; wake direct waiter instead of refusing on snapshot), `.done/260924-feat-pi-agent-channel-approval-decisions.md` (single-use cmd binding, ack before start, discard on disconnect), `.done/261224-feat-owner-approved-external-dir-write-grant.md` (Owner sentinel + ordered revalidation), `.done/261226-bug-claude-worker-missing-approval-answerer.md` (real-process backend verification).
- `wsmeta/store.go#L39` names `metadata.sqlite`. `wsmeta/store_schema.go#L712-L723` defines the existing HTTP auth proposal table. Its rows are durable, whereas broker approvals are RAM-only.
- Stored slots have generations. `wshttpauth/store.go#L153-L159` returns zero for linked OpenRouter. The linked branch bypasses stored-slot pinning and returns before the ordinary grant recheck (`wsdashboard/http_auth.go#L298-L310`, `wsdashboard/http_auth.go#L345-L365`). The linked credential comes from the provider source (`http_auth.go#L500-L515`).
- `Runner.Deliver` may queue mail and return a nil error after wake refusal (`wsagent/agent_delivery.go#L57-L80`). The historical Pi wait in 260905-bug-ws-pi-approval-relay-deadlocks-under-agent-wait is a precedent. No `agent.wait` declaration appears in `mcp/toolsot/19_agent.d.ts`. The batch mechanism holds group mail (`wsagent/agent_collection.go#L22-L55`). The synchronous exploration and research windows use restricted children (`mcp/whiteboard_explore.go#L143`, `wsagent/web_research_runner.go#L584`).

## Prior Decisions

- 5c36b6b36d (2026-12-26, commit): "Nonce is bound to (request_id, slot_id as sent) plus requester, recipe target and slot generation at mint" — bearing: supports
- b7447069ef (2026-12-26, commit): "raw secrets never reach agents, errors, resp.Request, URLs, or redirect hops" — bearing: constrains
- 65e5380c5c (2026-12-27, commit): "Owner (9842)=a split ws/curl async execution from recursive parent approval and directed landing ws/curl async first as prerequisite (blocked-by)." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/agent_admission.go, mcp/curl.go, wsdashboard/http_auth.go, wsmeta/store_schema.go, wsdashboard/assets/dashboard-settings-http-auth.js |
| scope.surface | cross-module | Runner approval and admission, MCP decision action, HTTP auth, SQLite and dashboard settings |
| scope.new_public_symbol | yes | Ancestor decision action and Owner-only delegable endpoints in Phase 1 |
| scope.new_type_contract | yes | Pre-detach pending response with approval_id, single-use digest and per-slot delegable metadata |
| scope.test_surface | existing | wsagent/runner_approval_fold_test.go, mcp/curl_test.go, wsdashboard/http_auth_test.go, wsdashboard/http_auth_settings_asset_test.go, wsi18n/http_auth_test.go |
| complexity.reuse_points | confirmed | grantAncestor, Runner.Deliver, HTTPAuth.resolveSession, httpAuthTarget.check and wsmeta/store_schema.go#L712-L723 |
| complexity.side_effect_risk | high | Approval wakes other conversations and controls credential use across retries and slot edits |
| risk.correctness | high | Prepared file bytes, single-use consumption, timeout, child exit and live authorization must stay consistent |
| risk.fit | high | The linked provider skips stored-slot generation checks and Ticket 1 changes the live access gates |
| risk.test | high | Real-process approval, concurrent retries, restart, strict decoding and 11 locales |
| risk.security_or_contract | high | Owner-only metadata, ancestor identity and digest binding govern secret injection |

## Phases

### Phase 1: Generic Recursive Approval Broker Core, `delegable` Side-Store/UI, and `ws/curl` Secret Delegation

- **Generic recursive parent-chain approval broker (`wsagent/` + `mcp/` + `wsdashboard/`):**
  - Maintain RAM-only pending approval records keyed by unique `approval_id`, bound to requester identity, capability kind/scope, immutable request digest, expiry deadline, and per-child/global caps with identical-request de-duplication and bounds per (9858).
  - Walk `Record.Parent` cycle-safely upward (`grantAncestor` pattern) to find the nearest live/wakeable ancestor eligible and authorized to approve the requested capability; if no ancestor is eligible (or the slot is not `delegable`), escalate directly to the human Owner via a daemon-owned approval card / session-independent dashboard queue (strictly isolated from `execAnswers`).
  - Deliver ancestor approval requests via `Deliver(..., SystemNotice: true)` with separated daemon-verified facts and fenced untrusted child justification; expose a dedicated ancestor decision tool/action (refused over `daemon.curl` and validated against ancestor identity, Owner sentinel, and live authorization).
  - Apply `(9850)` deadlock and lifecycle rules: wake/detach only an existing direct synchronous waiter targeting the requesting child. No such waiter is identified for writable curl callers in this checkout. Use normal delivery and escalate to the Owner on wake refusal, ancestor close or bounded unanswered timeout. Mark pending-approval children in daemon state (`wsagent/agent_admission.go:223-240`) so parents do not mistake a waiting child for finished/idle.
  - At each terminal decision clear that request's waiting marker and deliver one system notice to the live child, including denial and expiry per (9857). Keep other active waits counted. On graceful shutdown settle pending requests as denied. After abrupt daemon loss apply (9864) on resume, with no restored authority, stale wait marker or automatic retry (`wsagent/runner_events_approvals.go#L14-L35` is a restart denial precedent).
  - Persist approved single-use decision in daemon RAM state before waking the child via `Deliver(..., SystemNotice: true)`; consume atomically at most once when the child re-issues the exact `ws/curl` request (`(9847)=a`), discarding without replay on child exit, grant revocation or slot deletion (`PurgeCurlSlot`), or daemon restart.
- **`delegable` metadata side-store and HTTP auth settings UI (`(9843)=a`, `(9850)`):**
  - Store per-slot `delegable` boolean (default `false`) in an additive `metadata.sqlite` table keyed by slot ID, leaving `wshttpauth` sealed files untouched (`v0.57.0` `DisallowUnknownFields` T0-safe) and supporting opt-in toggling for both user-registered slots and the synthesized read-only linked OpenRouter slot.
  - Expose Owner-only toggle endpoints (reject `delegable` on the proposal path into `ValidateProposal` without extending the sealed `Slot`), update HTTP auth settings UI (`assets/dashboard-settings-http-auth.js` + all 11 locales), and invalidate affected pending approvals and pinned requests (including bindings outside `httpAuthSameBinding` for the linked provider) when `delegable` is turned off or the slot/grant changes. Apply the read-failure rule (9863).
- **Wire `ws/curl` ungranted secret hook into the broker:**
  - For writable non-leads (pending 261227-feat-ws-curl-async-job-model), identify the ungranted match during submission. `httpAuthNotGranted` currently sees slots only (`wsdashboard/http_auth.go#L134-L136`, lines 268 and 282). Keep ambiguous selections fail-closed. Prepare the payload under live caller file and authority checks before credential access (`wsdashboard/curl_host.go#L82-L94`, lines 123–165).
  - Bind (9838) and (9862) to the selected slot and generation, method, normalized target including exact query, caller headers, logical body, ordered file descriptors and the actual file bytes. Check for an exact unconsumed decision before detaching. Otherwise open or deduplicate the request, discard prepared bytes and return `state: "pending"` and `approval_id` per (9859). Update the generated TypeScript response shape and Code Mode catalog to include this outcome.
  - Recompute on retry and send only the same verified preparation without reopening files. Require the approved generation at consumption. After consumption allow only the existing same-binding token refresh transition for rotatable credentials (`wsdashboard/http_auth.go#L345-L361`, lines 524–531), then enforce strict pin checks again. Revalidate request-scoped `Granted` for both stored and linked slots through credential access, dial and round trip (`mcp/curl.go#L175-L180`, `curl_transport.go#L96-L98`, lines 180–183).
- **Verification boundary:**
  - Existing coverage includes `wsagent/runner_approval_fold_test.go#L133-L260`, `mcp/curl_test.go#L324-L358`, `wsdashboard/http_auth_test.go#L330-L392`, `wsdashboard/http_auth_test.go#L572-L619`, `wsdashboard/http_auth_settings_asset_test.go` and `wsi18n/http_auth_test.go`.
  - Go unit and integration tests (`-race`, unified waits per `ai-docs/manuals/testing.md`, plus real-process backend test coverage per `.done/261226-bug-claude-worker-missing-approval-answerer.md`) covering:
    1. Non-lead subagent denied `default-shared` (including OpenRouter) and explicit slots without approval; non-delegable slots skip lead and escalate directly to Owner; `delegable=true` slots route to authorized lead ancestor and approve single-use without hitting Owner.
    2. Request-digest & single-use enforcement: approving GET `/a` cannot be replayed on POST `/a`, GET `/b`, changed query, headers, body or files, or after a pre-consumption slot generation change / `delegable` toggle-off / `PurgeCurlSlot`; single-use approval cannot be consumed twice; retry trusts daemon state only, never mail text.
    3. Deadlock, timeout & lifecycle: ancestor refusing wake, closing, or timing out escalates cleanly to Owner; verify normal delivery and escalation without a synchronous waiter, and targeted wake only if a matching waiter exists; pending child is marked waiting and not prematurely reported idle/done; daemon restart discards pending approvals without replay; `daemon.curl` cannot answer broker decisions; the proposal path into `ValidateProposal` rejects agent attempts to set `delegable`; non-hosted root fallback works via session-independent queue or fails closed cleanly.
    4. Confirm exact multipart retries across distinct boundaries, no file reread after digest verification, and same-binding refresh only inside an authorized request. Check redacted query/header facts and metadata read failure routing. For default, wait-override and `async: true` calls through direct MCP and Code Mode, assert pending without a job or send, followed by ordinary execution only on authorized reissue.
    5. Use a fake clock for stage deadlines, approval expiry and duplicate submissions at both caps. Verify a deliberate repeat after denial uses a new approval ID with no carried authority. Verify final denial, Owner expiry and drain each release the hold and wake the live child once. Verify one expiry notice for an unused approval, none after consumption, and the conditional one-time denial on resume after abrupt restart without durable broker state. Simulate a failed first send and verify the next accepted input carries the notice once, with no recovery-only wake.
    6. Compatibility & UI: a `v0.57.0`-strict `DisallowUnknownFields` decoder still opens the `wshttpauth` store after toggling `delegable` on both normal and synthesized OpenRouter slots; frontend and 11-locale (`wsi18n/tables/*.json`) tests pass for the HTTP auth `delegable` UI.

### Result (5b53846430) - 2026-12-28

- Implemented the recursive in-memory approval broker and its first client, managed HTTP credentials for writable subagents. Direct MCP and Code Mode return `pending` with an `approval_id` before job creation. The child reissues the exact request once after approval. The digest binds the slot, generation and policy, method, target, caller headers, output options, logical body, ordered file descriptors and prepared bytes. Authorized transfers reuse the verified bytes and keep checking live access.
- Added `agent.decide_approval` for the authorized hosted lead and a separate Owner queue and per-slot delegation switch in HTTP auth settings, including the linked OpenRouter slot and all 11 locales. Metadata read failures route to the Owner. Only the Owner can change delegation. A slot edit preserves the per-ID setting but invalidates earlier approvals.
- Kept active limits at 8 per requester and 32 total, with backpressure at 16 and 64 including settling notices. The 90-second stages use independent timers. No writable-child synchronous waiter exists in this checkout. Pending holds and genuine system notices handle admission, expiry, escalation and drain. First accepted new worker input after daemon loss carries conditional denial, including continuation paths. Durable retries replay their frozen text.
- Compatibility is T0 against tagged `v0.57.0` for `0.57.1` on develop. Scenario Sheet Row 132 records the additive `http_auth_delegation` table in `metadata.sqlite`. The sealed `wshttpauth` package has no diff against the tag. Strict decoding and unchanged sealed bytes after stored and linked toggles passed.
- Verified locally on macOS with Go 1.23.12. Targeted `GOMAXPROCS=2 go test -race -count=5` passed in wsagent, wsdashboard, mcp and wsmeta (3,220 tests and subtests, no skips or warnings). Tests cover all four active backend protocols over fixture holders, fake clock limits, nonce and identity boundaries, direct and Code Mode wait modes, no prior send, multipart retries, live withdrawal and restart.
- Native macOS arm64 and Windows amd64 `go vet ./...`, harness-name and Go/JS wait guards, Windows static guards, wsi18n, package generation and check, settings and manifest contracts, catalog freshness and TypeScript syntax passed. The full toolgen suite passed after a filter matched no tests. Two opt-in resource regeneration tests skipped.
- Frontend build and verify passed with 8,572 tests, three unrelated opt-in Chromium skips and two size markers for unchanged scenery and remote-chat bundles. The isolated headless HTTP auth browser suite checked 64 posts and 152 API responses. A separate mocked keyboard test kept focus on the switch through delayed readback.
- Full pre-merge review of `a708b0341e..5b53846430` recorded clean independent large-tier receipts for correctness, fit, test and performance. No Critical or Important findings. Minor notes concern duplicate helpers, wording in four locales, and startup notice IDs retained until restart for children that never resume. The test at `request_approval_recovery_test.go:163` uses graceful shutdown despite its comment. Crash-path notice and lost authority are tested separately. Pi RPC has live approval delivery coverage without a dedicated rejoin case.
