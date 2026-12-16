---
title: 화이트보드 전담 사이드카 에이전트와 동기 우선 실행 도구
related: [261214-research-whiteboard-sidecar-agent]
---

# Persistent Whiteboard Sidecar Agent and Sync-First Execution

## Background

Move board authoring out of the lead's context while preserving exact discussion IDs and ordinary child-agent communication. The lead interprets user intent and decisions; a persistent board specialist owns rendering and board memory. The confirmed Outcome Ledger of 261214-research-whiteboard-sidecar-agent supplies authority; its Proposals, Open Questions, and earlier narrative do not settle this ticket.

This is accepted implementation backlog, not ready for dispatch until the decision queue below is resolved and the required promotion reviews complete. This drafting change edits no application source.

## Decisions

- **Research Outcome Ledger (2931), owner-confirmed 2026-12-14:** activation is strictly per lead session and opt-in. Opting in switches the lead prompt and exposed board tools. The lead retains only `whiteboard.execute` and `whiteboard.explore` as its board surface; remove raw board authoring/query rules and tools from that lead. Execution must return deterministic mappings from every passed item/intent to its assigned `(nn)`, panel, and entry IDs as applicable. The sidecar retains `whiteboard.explore` and may delegate bounded work to `small` subagents. No custom async queue or idempotency engine for timeout spills.
- **(5033)=c, including Owner note:** standard subagent plumbing plus thin `whiteboard.execute` sugar, with **one persistent reusable sidecar per lead session**. Auto-spawn on first use; reuse its board memory/context across calls; auto-revive/rebind across compaction and restart. Default execution waits up to **60 seconds**, returning results and minted IDs inline in the same two-pass turn; timeout automatically falls back to ordinary async completion mail. A **daemon-issued `board-sidecar.json` write marker** grants the designated sidecar board-write authority; ordinary subagents remain blocked. Reject pure-async silent-on-success (5033)a, pure-async always-notify (5033)b as the overall architecture, raw spawn/mailbox without the sugar tool, and dynamic `agent.grant` board-write delegation.
- **(5034)=a:** reduce the lead's board-specific prompt to approximately **10–15 lines** covering communication, interpretation of user answers/selections/close requests, and calling `whiteboard.execute`. Move XML/panel/`<ws:view>` grammar into the sidecar playbook. Implement in the two dependent phases below.
- **Owner addition, 2026-12-16 14:25 KST:** add bundled playbook **`whiteboard-executor`**; its default role routing targets **`@lead.medium`**, the lead session's own harness at medium size. Follow canonical package/resource authoring and routing rather than pinning a harness.
- **Owner addition, 2026-12-16 14:25 KST:** sidecar-committed updates mix/append smoothly into the **parent lead's chat stream at commit/arrival time**, both inside the synchronous window and after detachment. Do not splice updates retroactively into earlier turns.
- **Owner addition, 2026-12-16 14:26 KST:** `whiteboard.execute` exposes **`async?: boolean`, default `false`**. False waits up to 60 seconds, then falls back to mailbox completion automatically; true dispatches to the persistent sidecar and returns immediately. Explicit-async success-notification policy remains open below.
- **Research rejections:** do not retain a direct JSON authoring control plane on the opted-in lead, enable a global always-on sidecar, or sacrifice synchronous ID return.

## Constraints

- Shipped prompts and tools must work in downstream projects with only installed resources. This ticket's repository paths and decision citations are implementation evidence, never dependencies to copy into shipped prose. Use runtime conventions/config hooks and namespace rendering.
- Read before implementation: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/skill-authoring.md`, `ai-docs/manuals/wsflow-mirroring.md`, `ai-docs/manuals/ws-mcp.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, and `ai-docs/manuals/testing.md`.
- If config catalog/manifests/settings are changed, also read `ai-docs/manuals/config-settings-ui.md`. If dashboard/frontend rendering changes are required, read `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/live-ui-workflow.md` before those edits.
- Use canonical `agents-plugin-wsflow/rsrc/` and grouped `agents-plugin-tool/` sources, generated schema/resource inputs, and package drift checks. No new loose root module. Fresh-reader audit applies to the new playbook.
- Bound active lifecycle/marker caches; recover cold sessions lazily. Classify new state before choosing storage: immutable identity marker as type-5 blob, mutable lifecycle metadata as type 2, board history as type 4, chat/mail as type 1. Do not introduce per-call directory scans, heartbeat rewrites, or process probes where in-process routes exist.
- Use configured execution profiles and locked execution for builds/tests; do not hardcode machine names in this ticket or shipped guidance. New tests use unified wait helpers, fake clocks for timeout races, independent setup, and OS/CI-safe assumptions.
- Compatibility is unresolved in (5275). A T3 choice requires explicit owner approval and a minor track branch; do not infer approval from acceptance of the sidecar feature. T4 must not ship.

## Prior Art and Source Evidence

All paths below are repository-relative; line numbers refer to the drafting checkout. Re-find symbols before editing. Findings describe existing behavior, not unconfirmed implementation choices.

### Inline execution, markers, and the write gate

- `agents-plugin-tool/internal/mcp/whiteboard_explore.go:53-66`: explore currently defaults to **30 seconds**, permits `wait_sec` in 0..60, and accepts `async`. This is the sync-first pattern, not evidence that its default is already 60. Admission binds its daemon marker before exposing the child key at lines 86–109; completion/detachment races are handled at lines 125–164.
- `agents-plugin-tool/internal/wsagent/owned_turn.go:21-41,62-96`: atomic result ownership selects inline versus mailbox delivery. **This is an ephemeral child lifecycle:** it closes after report/cancel; `agents-plugin-tool/internal/wsagent/spawn.go:444-468` also closes when an owner is present. Reusable sidecar turns cannot attach this unchanged and expect persistence.
- `agents-plugin-tool/internal/mcp/whiteboard_explorer.go:15-26,93-149`: daemon-written `board-explorer.json` is outside `recordParts`, bound before key exposure, checked against direct parent and live top-level lead. Prompt comments grant no authority. It admits only two non-touching reads; cache entries are bounded at lines 48–85.
- `agents-plugin-tool/internal/mcp/session_sublead.go:13-25,48-75,118-143`: immutable `sublead.json` is an existing **status-only** child-to-parent-board precedent, surviving key rewrites. `agents-plugin-tool/internal/mcp/server_inventory.go:493-503,552-576` gates discovery/execution; normal children are refused, explorers get only reads, and marked sub-leads remain scoped.
- `agents-plugin-tool/internal/mcp/server_dispatch.go:243-258` applies the access gate and rewrites an admitted child call to the owner's board key. `agents-plugin-tool/internal/mcp/whiteboard_tools.go:174-184,222-247,284-285` distinguishes the status path, attribution and stamping. Extend the designated capability without accidentally promoting explorer/status children or granting arbitrary parent-key writes.

### Standard agent lifecycle, routing, and prompt recovery

- `agents-plugin-tool/internal/wsagent/agent_playbook.go:206-224`: `AgentSpawnPlaybook` uses the standard admission/spawn path with the rendered playbook. `agents-plugin-tool/internal/mcp/mailbox_tools.go:287-314` enqueues ordinary reply-ID mail and records history. Reuse these paths for follow-up delivery rather than a new queue.
- `agents-plugin-tool/internal/wsagent/record.go:189-193` persists `Parent`; `agents-plugin-tool/internal/wsagent/spawn.go:826-850` lists indexed per-parent children, including closed records. `agents-plugin-tool/internal/wsagent/runner_startup.go:353-385` restores conversations/mailbox watchers and wakes queued work. These are recovery primitives, **not an existing sidecar binding guarantee**.
- `agents-plugin-tool/internal/mcp/workflow_manual.go:267-290` assembles restore context including direct children. `agents-plugin-tool/internal/mcp/whiteboard_text.go:90-100,118-149` injects command syntax and the full board playbook into the lead manual; `agents-plugin-tool/internal/wsagent/runner_instructions.go:172-182` injects full/summary view guidance. Restore quick-card injection at `agents-plugin-tool/internal/mcp/workflow_manual.go:135-147,215-218` must also respect the opted-in light lead surface.
- `agents-plugin-tool/internal/mcp/config_registry.go:687-697` declares role routing with `@lead.<size>` targets. `agents-plugin-tool/internal/wsconfig/tier_routing.go:674-705` parses concrete lead-size tokens and resolves the dynamic terminal to the actual lead harness; `agents-plugin-tool/internal/mcp/tier_routing.go:224-240` handles render recommendations. This supports the confirmed default `whiteboard-executor -> @lead.medium`; it is not a request to add a new routing language.

### Chat projection, whiteboard mode, and provenance

- `agents-plugin-tool/internal/mcp/whiteboard_tools.go:248-256` projects accepted effects once after observed commit; lines 268–276 warn against replaying accepted commands to recover missing chat history.
- `agents-plugin-tool/internal/mcp/whiteboard_effects.go:10-50` resolves the owner's live session, scrubs keys, flushes tools, and appends a `whiteboard-effects` entry under existing ring ownership/locks (or hosted append). Projection is best-effort; recovery does not replay it. Rebinding a sidecar commit to its verified owner's key is the extension point for arrival-time mix-in, not a claim this feature already exists.
- `agents-plugin-tool/internal/wslive/whiteboard_effects.go:17-24,39-87,109-112` encodes bounded v1 effects into existing ring fields and validates the closed display contract. `agents-plugin-tool/internal/wsdashboard/pageview_session.go:167-175` decodes effects/fallback; `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:501-503` renders the rich update card. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-conversation.js:237-249` demotes redundant tool wrappers when a rich card exists.
- Reuse the committed-effects projection for the parent stream in both timing modes, with one projection attempt per committed update; mailbox completion delivers results/IDs, not a second board card. Preserve current bounded envelopes, ring ownership, fallback and best-effort failure semantics. These existing invariants constrain the implementation; there is no new durable exactly-once projection/replay engine.
- `agents-plugin-tool/internal/wsagent/whiteboard_only.go:52-67,182-242` keeps sticky mode and compares the board revision at turn start/end. An unchanged board plus a lengthy final reply stages a one-shot advisory; a brief acknowledgement does not. Merely calling execute is not currently a board mutation.
- `agents-plugin-tool/internal/mcp/whiteboard_inputs.go:14-20,61-74,85-115` stamps immutable entry provenance using drained inbox records, prior evidence/floors and commit sequence. `agents-plugin-tool/internal/mcp/whiteboard_tools.go:240-247` skips stamps for the existing sub-lead path. A delayed sidecar write needs explicit input ownership; reading whichever inbox happens to be drained later risks attributing a newer turn.

## Open Decision Queue

Only this section contains unresolved choices. Recommendations are not authorization. Resolve relevant items before implementation/promotion; do not copy them into Decisions without confirmation.

### (5275) Compatibility verdict and mixed-version behavior

- **Class:** policy.
- **Options:** (a) preserve legacy calls, capability-gate sidecar use and retain new metadata through old writers, targeting T0; (b) accept strictly display-only T1 degradation where proven; (c) T2 only with demonstrated retained-data reconstruction; (d) explicit T3 minor boundary if old readers/writers or calls cannot remain safe.
- **Recommendation:** (a), subject to a directional writer/reader/reopen fixture matrix; no settled whole-feature tier yet.
- **Rationale/evidence:** new daemon serving legacy calls can be T0 if handlers remain compatible; old daemon receiving `whiteboard.execute` refuses unknown tools at `agents-plugin-tool/internal/mcp/server_dispatch.go:653`, and undeclared arguments are checked at `agents-plugin-tool/internal/mcp/tool_arguments.go:126-139`. Do not send new calls to old servers without gating. Marker files can follow the preserved-outside-parts precedent at `agents-plugin-tool/internal/mcp/session_sublead.go:19-24` and `agents-plugin-tool/internal/mcp/session_layout.go:366-368`. Current `Record` preserves unknown top-level members at `agents-plugin-tool/internal/wsagent/record.go:350-357,399-423`, which supports a T0 candidate only for writers with that implementation, not every historical binary or nested/config field. New-version reopen must rebind retained identity, not replay board mutations. T1 requires no data mutation, T2 actual reconstruction; no current evidence justifies either blanket label. Blocking an old connection is T3 (`agents-plugin-tool/internal/wsdashboard/proxy.go:267-270`), while a role permission refusal before writes is not tool removal. Validate exact old/new versions, config writers, startup reconciliation and ring readers before settling the highest tier.

### (5276) Execute payload, mapping, and error envelope

- **Class:** technical.
- **Options:** (a) concise English brief with keyed intents and optional ID floor; (b) typed operations; (c) both.
- **Recommendation:** (a), with a compact default text response and explicit JSON opt-in for stable parsing; decide exact field names/types and schemas before code.
- **Rationale:** preserve the confirmed per-intent mapping to `(nn)`/panel/entry and `async?: boolean = false`, plus unambiguous completed/in-flight/failed outcomes. Settle partial commits, malformed/missing mappings, cancellation, no-op requests, input references, and ticket floor handling together. Existing response formatting is at `agents-plugin-tool/internal/mcp/whiteboard_explore.go:168-180`; `ai-docs/manuals/ws-mcp.md:35-44` prefers compact text by default. Research's proposed JSON envelope is not settled API authority.

### (5277) Persistent identity, overlap, and recovery/rollover

- **Class:** technical.
- **Options:** (a) rediscover/rebind one durable designated child, compact its context through standard lifecycle, replace only an unusable child with a bounded handoff; (b) eagerly replace on every recovery event.
- **Recommendation:** (a); determine exact durable binding location, replacement boundary, busy-call behavior and handoff contents before implementation.
- **Rationale:** one reusable sidecar and auto-recovery are fixed; exact mechanisms are open. Specify concurrent first-use admission, sequential reuse, overlapping execute calls without a custom queue, lead/sidecar compaction, restart during inline/detached execution, expiry/failure/quota, stale marker revocation and owner closure. Preserve board IDs and context while preventing two authorized writers. Existing owned turns close children (`agents-plugin-tool/internal/wsagent/owned_turn.go:36-41`); persistent binding must explicitly adapt that constraint. Ordinary parent/child and restart primitives are cited above.

### (5278) Opt-in control and rollout

- **Class:** policy.
- **Options:** (a) session-only explicit activation, initially disabled, with a named session control and legacy behavior when absent; (b) a different activation/default within strict per-session opt-in.
- **Recommendation:** (a); settle exact config key, activation entry point, disable/in-flight behavior and prompt/catalog refresh timing.
- **Rationale:** global always-on is rejected and per-session opt-in fixed. The exact key/default mechanics have not been approved. Keep lead prompt, tool discovery and execution authority consistent at fresh launch, toggle and restore; no state where the lead is stripped but execute unavailable. Follow settings catalog/manifests together if that surface is selected.

### (5279) Whiteboard-mode warning and input provenance synchronization

- **Class:** policy.
- **Options:** (a) track admitted pending execution for warning deferral and bind input provenance to the originating request; (b) keep revision-only warning behavior and stamp only inputs established at commit; (c) another explicitly specified rule.
- **Recommendation:** (a), with deferral ending on failure/cancel and no guessed provenance; settle exact capture/floor and failure behavior rather than treating dispatch as a successful write.
- **Rationale:** prevent false no-write warnings after timeout without hiding a failed update, and prevent late writes from claiming newer user inputs. Define concise semantic routing for answers, selections, comments and close requests to the stripped lead. Evidence: `agents-plugin-tool/internal/wsagent/whiteboard_only.go:218-242`, `agents-plugin-tool/internal/mcp/whiteboard_inputs.go:85-115`, and the existing stamping exclusion at `agents-plugin-tool/internal/mcp/whiteboard_tools.go:240-247`.

### (5280) Explicit-async completion notification

- **Class:** policy.
- **Options:** (a) `async: true` always sends ordinary completion mail, including success; (b) silent-on-success, wake-on-error only for explicitly async calls.
- **Recommendation:** (a), matching normal child reports and preserving deterministic ID delivery without a lookup.
- **Rationale:** optional immediate dispatch is confirmed, but its success-wake policy was explicitly left open by the owner. This does not reopen the rejected pure-async architecture; default calls remain sync-first, inline completion avoids duplicate mail, and timeout fallback uses normal completion mail. Chat card projection at commit time is independent of this notification choice.

Last ID: (5280)

## Phases

### Phase 1: Core persistent executor and sync-first tool

Depends on resolving (5275)–(5277) and the explicit-async policy (5280). Establish the core in a bounded reviewable slice; opt-in lead rollout remains Phase 2.

- Add bundled `whiteboard-executor`, default routed to `@lead.medium`, owning board grammar/rendering, language-aware authoring, deterministic ID reports, and its board context. Preserve bounded exploration delegation.
- Add daemon-issued `board-sidecar.json` admission and owner binding before child key exposure. Allow full board updates only for the designated sidecar capability in this delegation path; ordinary workers and read-only explorers remain blocked, and existing status sub-leads retain only their status scope.
- Auto-spawn once per lead, reuse subsequent calls and context, and integrate ordinary parent/child persistence and mailbox steering. Adapt result ownership so completion does not close the reusable sidecar.
- Implement `whiteboard.execute` with confirmed `async?: boolean = false`: default up to 60s inline results/IDs, timeout automatic ordinary mailbox fallback, true immediate return. Implement the settled payload/result/error contract; no new async queue/idempotency engine.
- Route sidecar-committed effects through the verified owner board key into the parent's existing chat projection at commit/arrival time, without retroactive turn splicing. Distinguish board commit from best-effort chat append and result mail.

**Verification boundary:** fast compile plus focused MCP/runner tests for marker issuance/forgery/wrong-parent/dead-owner denial, explorer/status/ordinary-child isolation, correct lead harness at medium routing, concurrent first-use singleton, multi-call context reuse, completed IDs, immediate async, 60s timeout via injected clock, completion/timeout/cancel races and one result-delivery path. Check partial commit/no-op/failure and one parent rich-card projection attempt in inline and detached modes; no duplicate card from completion mail, failed append or retry. Exercise old/new directional compatibility fixtures selected by (5275). Audit the playbook with a fresh reader; run affected bundled-resource/schema drift contracts.

### Phase 2: Recovery, async consistency, provenance and opt-in prompt cutover

Depends on Phase 1's landed Result and resolution of (5278)–(5279). Complete the confirmed automatic recovery and activate only through the settled per-session opt-in control.

- Recover/rebind the same reusable child across lead and sidecar compaction/restart; implement settled context rollover and unusable-child handoff. Keep one designated writer and stable board IDs; reconcile interrupted inline/detached turns through ordinary child/mail lifecycle.
- Make pending/completed/failed execution, warning behavior and provenance follow the originating user interaction across turn boundaries. Preserve input stamps/floors without crediting later answers or muting real failures. Keep parent chat updates append-at-arrival under concurrent lead work and restore.
- Add the settled opt-in control and prompt/catalog cutover. Limit lead board-specific rules to approximately 10–15 lines for communication/answers/selections/close requests and execute calls; migrate full XML/panel/view syntax to the executor. Cover fresh, compaction and restart assembly so removed instructions do not return through quick cards or view injection. Preserve unrelated command guidance when shared with other tools.
- Maintain non-opted-in behavior and configured rollout defaults. Capture before/after prompt bytes and substantive board rules for the supported lead harnesses.

**Verification boundary:** focused integration tests for repeated calls over compaction/restart, rollover/failure/expiry/quota and owner closure, stale-child authority, busy-call behavior, pending async completion after the lead turn ends, correct warning cancellation/rearming, and per-request inbox/chip provenance including newer intervening input. Verify parent stream arrival order and single rich cards during async/restore without replaying accepted board commands. Assert prompt/tool parity for opt-in/off, fresh/restore and supported harnesses; exercise answers/selections/comments/close requests end to end. Measure spawn reuse, file operations per action, bounded active memory and lazy cold recovery. Use frontend fast gates and a live visual peek if rendering changes; broad unfiltered browser/race sweeps belong to integration/CI, not this bounded ticket's edit loop.

## Draft Verification

Before committing this ticket, run `tickets.verify` for its path and require `OK: true`, zero findings and zero warnings; inspect the diff for confirmed-only Decisions, the ID fence, host neutrality and exact source citations. Source implementation tests are future phase work, not evidence claimed by this documentation commit.
