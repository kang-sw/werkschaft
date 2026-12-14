---
title: "서브에이전트 메일 5초 디바운스·mailbox.send 우선 보고 및 spawn_batch 소프트 폐기"
---

# Subagent 5s Mail Debounce, `mailbox.send`-First Reporting, and `spawn_batch` Soft Deprecation

## Background

During `v0.55.7` dogfooding, subleads and workers that emitted a long structured final report only in turn output occasionally lost or delayed report delivery when `HeldTurn` / `bgGraceTimer` / `holdsReport()` held `turn_done`, or woke their parent twice when sending a mid-turn `mailbox.send` shortly before `turn_done`. Meanwhile, `agents-plugin-tool/internal/wsagent/runner_instructions.go:64-66` currently forbids spawned children from using `mailbox.send` for final reports, even though `mailbox.send` is durable and immediate.

In parallel, `agent.spawn_batch` and `agent.collection_release` added complex collection-hold and batch-delivery machinery that no live shipped playbook, skill, or manual calls (`agents-plugin-wsflow/` has zero callers). With `mailbox.send`-first reporting and a lightweight 5-second parent-side subagent-mail debounce, ordinary `agent.spawn` / `agent.spawn_playbook` calls cover multi-agent fan-out without exposing batch collection tools to LLMs.

The owner settled both directions on `develop` handoff (`(3819)=a` and `(3821)=a`), targeting `v0.55.8` under T0 patch compatibility.

## Decisions

- **(3819) Subagent `mailbox.send`-first final/blocked/ask-user reporting + 5s parent subagent-mail debounce with early `turn_done` flush:**
  - Spawned subagents that hold `mailbox.send` send their `done` / `blocked` / `ask-user` reports to their direct parent via `mailbox.send` first, instead of relying solely on final turn output (`agents-plugin-tool/internal/wsagent/runner_instructions.go:64-66` and shipped `agents-plugin-wsflow/rsrc/` report playbooks).
  - The runtime debounces subagent-to-parent mail (`relation == "child"`) on the parent for `5s`, flushing early immediately when `turn_done` arrives so a child's `mailbox.send` report and its `turn_done` notification coalesce into a single parent wake/delivery instead of waking the parent twice, while still waking the parent at `5s` if `HeldTurn` / `holdsReport()` holds `turn_done` or if the child keeps working after sending progress/questions.
  - Peer-lead mail (`relation == "peer"`), user/remote-chat mail (`relation == "remote"` / `"remote-owner"` / `"remote-room"`), parent mail, and system mail stay immediate (`0s` delay).
  - **Compatibility Tier: T0 transparent.** No MCP wire schema, `/mcp` hello, ring record shape, or tracker/store on-disk format changes; `0.55.7` and `0.55.8` sessions read and write identical `wsmailbox` envelopes (`agents-plugin-tool/internal/mcp/lead_mail.go:197-281`, `agents-plugin-tool/internal/wsmailbox/memstore.go:1014-1043`).
  - Rejected: keeping `mailbox.send` forbidden for final reports and relying solely on `turn_done` (vulnerable to `HeldTurn` delays and lost turns); debouncing all inbound mail including peer leads and remote users (unacceptable latency on interactive turns).

- **(3821) Soft-deprecate `agent.spawn_batch` and `agent.collection_release` in `v0.55.8` (T0 patch-safe; hard removal deferred to `0.56.0`):**
  - Hide `agent.spawn_batch` and `agent.collection_release` from default LLM tool discovery and mark them `[Deprecated]` in `agents-plugin-tool/internal/mcp/toolsot/19_agent.d.ts` (regenerating `tools_generated.go` and `testdata/tools_golden.json`) and docs, directing callers to `agent.spawn` / `agent.spawn_playbook`.
  - Keep the server handlers (`agents-plugin-tool/internal/mcp/agent_batch.go`, `agents-plugin-tool/internal/mcp/server_dispatch.go:609`, `agents-plugin-tool/internal/wsagent/agent_batch.go`, `agent_collection.go`, `collection_delivery.go`) registered and functional (not no-op'd) throughout `0.55.x` so any existing `0.55.7` or scripted caller continues to work cleanly until `0.56.0` removal.
  - **Compatibility Tier: T0 transparent.** Existing callers that invoke `agent.spawn_batch` or `agent.collection_release` directly (`tools/call`, `ws/call`, or `ws/do`) succeed with identical behavior; no T3 minor bump is required in `v0.55.8`.
  - Rejected: removing the MCP handlers or converting them to no-ops in `0.55.8` (would break existing `0.55.7` callers or trigger a T3 minor bump); leaving them advertised in default LLM tool catalogs (wastes prompt tokens and lures models onto deprecated collection semantics).

- **(2926) Pre-`Drain` zero-side-effect `wsmailbox` peek + `LeadMailbox.watch` wake-on-arrival (`m.wake`):**
  - Add read-only `NamedQueueAutomatic` / `ReplyQueueAutomatic` peek helpers (`agents-plugin-tool/internal/wsmailbox/memstore.go:1014-1043`, zero disk I/O and reusing `visibleQueue`) and an optional `LeadMailbox` peek interface (checked via type assertion on `r.opts.Mail`, matching `DrainRingOrdered` at `runner_conv_input.go:38-40`) so `conv` delays `Drain` only when all queued visible envelopes have `relation == "child"` (and none are remote/user, peer, parent, or system / `agent:<id>`).
  - Wake `LeadMailbox.watch` (`agents-plugin-tool/internal/mcp/lead_mail.go:164-175`) on `m.wake` while parked in `pause(leadMailRetryBackoff, w.claimed)` (10s) so an `agent:<id>` `turn_done` report or peer/remote mail arriving during the 5s window triggers `changed()` immediately instead of stalling up to 10s.
  - Explicitly flush any active mail debounce timer on `ParentConversation` parents inside `deliver()` (`agents-plugin-tool/internal/wsagent/children.go:462-501`, which bypasses `wsmailbox`), keep `admitCollectionInputs` (`collection_delivery.go:205-207`) bypassing debounce, block `parkEligibleLocked` (`runner_park.go:368-390`) while debouncing, and stop the timer cleanly on `conv.loop` `defer`, `release`, `close`/`closeDurable`, and `letGo`.
  - Rejected: post-`Drain` in-memory buffering in `conv` (causes premature ring/history writes at `lead_mail.go:247-258`, split `formatMailBatch` headers across two `Drain` calls, and unpersisted message loss across daemon restart or terminal handoff).

- **(2927) First-arrival-anchored 5s coalesce window + hold during mid-turn parent steer (`steersMail()`):**
  - Start `mailDebounceTimer` once on the first child-only arrival (`var subagentMailDebounce = 5 * time.Second`, testable seam per `ai-docs/manuals/testing.md`) without resetting on subsequent child mail, and apply the same 5s / early-`turn_done`-flush gate even when the parent is mid-turn (`steersMail()`).
  - Rejected: trailing timer reset (lets chatty subagents starve the parent indefinitely) and immediate mid-turn steering (double-steers a running parent once on `mailbox.send` and again milliseconds later on `turn_done`).

- **(2928) Compact 1-line final-output echo after `mailbox.send` + preserve final-output-only for `mailbox: false` playbooks:**
  - Update `runner_instructions.go:64-66` (already guarded on `slices.Contains(p.WSTools, "mailbox.send")`) and `agents-plugin-wsflow/rsrc/` report playbooks (`delegate-report.md`, `worker-stop-protocol.md`, `review-handler/review-handler.md`, `ticket-handler/ticket-handler.md`, plus guide/section docs `delegate-section.md`, `run-section.md`, `wsflow-guide/wsflow-guide.md`, `wsflow-guide-capabilities-and-flows.md`) to send the structured `done`/`blocked`/`ask-user` report via `mailbox.send` first and emit only a brief 1-line confirmation as final turn output; keep `mailbox: false` playbooks (`explore`, `web-research`, `whiteboard-explore`) unchanged as final-output-only.
  - Rejected: repeating the full structured report verbatim in both `mailbox.send` and final turn output (doubles parent context tokens when both arrive together on early `turn_done` flush).

- **(2929) Hide `agent.spawn_batch` / `agent.collection_release` in `filteredToolsFor` + `codeModeVisibleTools` while keeping `leadToolNames`, `runtime.json`, and `ws/do` runtime bindings for `0.55.x` T0 parity:**
  - Filter `agent.spawn_batch` and `agent.collection_release` out of `filteredToolsFor` (`agents-plugin-tool/internal/mcp/server_inventory.go:349-445`) and `codeModeVisibleTools` (`agents-plugin-tool/internal/mcp/code_mode_catalog.go:183-258`), hiding them from `tools/list`, `ws/call` discovery, `ws/doc`, and `ws/do` TS/Tier-2 catalog text, while marking them `[Deprecated]` in `toolsot/19_agent.d.ts:171-225` and preserving `leadToolNames`, `agents-plugin-wsflow/runtime.json:105-106`, `handleAgentTool`, and `doStaticPaths` (`do_tool.go:447-471`) — matching the existing `legacyPiToolNames` T0 pattern.
  - Rejected: removing them from `leadToolNames` and `runtime.json` in `0.55.8` (`runtime.json` enforces `"runtime_capabilities": {"match": "exact"}` at `daemon-selection.cjs:118`, `cmd/ws-mcp/main_test.go:269-303`, and `agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py:72-100`, which would break `0.55.7` launcher <-> `0.55.8` daemon T0 compatibility before `0.56.0`).

## Constraints

- **Implementation Conventions manuals (must be read before editing covered paths):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-wsflow/`, `agents-plugin-tool/`): all shipped prompt strings in `runner_instructions.go` and `agents-plugin-wsflow/rsrc/` must remain project-neutral (no `devenv` ticket stems, commit hashes, or repo-only rules).
  - `ai-docs/manuals/skill-authoring.md` (`agents-plugin-wsflow/rsrc/`).
  - `ai-docs/manuals/wsflow-mirroring.md` (`agents-plugin-wsflow/`): regenerate `agents-plugin-wsflow/rsrc/manifest.json` after editing any `rsrc/` markdown (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`) and verify `--check` + `agents-plugin-wsflow/tests`.
  - `ai-docs/manuals/ws-mcp.md` (`agents-plugin-tool/internal/mcp/`): regenerate `tools_generated.go` via `go generate ./internal/mcp` and update `testdata/tools_golden.json` after editing `toolsot/19_agent.d.ts`.
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`): maintain T0 patch compatibility across `0.55.7` <-> `0.55.8`.
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`): hot mail watch/peek paths must avoid redundant disk I/O (use in-memory `wsmailbox.Store` state under lock) and never tight-loop while debouncing.
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`): use an injectable/mockable debounce duration seam (like `bgResumeGrace` in `runner_events.go:545`) for fast deterministic unit tests; place any real-time 5s timing check under `//go:build timing`; keep `TestTestwaitRatchet` green (no raw `time.Sleep` or unallowed short `time.After`).
- **Out of scope for `0.55.8`:**
  - Hard-deleting `agent_batch.go`, `agent_collection.go`, `collection_delivery.go`, or removing `agent.spawn_batch` / `agent.collection_release` from `agents-plugin-wsflow/runtime.json` (deferred to `0.56.0`).
  - Rewriting `agent.reject_bare_spawn_tier` descriptions in `agents-plugin-tool/internal/mcp/config_registry.go:276` and all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json:4358` files (accurate while `agent.spawn_batch` remains callable in `0.55.x`; clean up during `0.56.0` removal).
- **Existing tests pinned to old wording or immediate child-mail delivery:**
  - Prompt literal tests in `agents-plugin-tool/internal/wsagent/`: `agent_prompt_test.go:45,73`, `hosted_prompt_test.go:313`, `playbook_mailbox_test.go:108`.
  - Child-to-parent mail timing test: `agents-plugin-tool/internal/wsagent/mail_routing_test.go:41-67` (`TestMailIsSteeredIntoARunningTurnWithItsRelation`).
  - Discovery/catalog tests in `agents-plugin-tool/internal/mcp/`: `code_mode_catalog_test.go:731,963,998-999`, `agent_tools_test.go:87`, `tool_catalog_test.go:340`, `tool_schema_size_test.go:177`, `do_tool_test.go:500`, `rig_studio_code_mode_test.go:193`, plus `agents-plugin-tool/cmd/ws-mcp/worker_tool_catalog_test.go`.
  - Existing `agent_batch` / `agent_collection` behavior tests must continue to pass while the handlers remain live in `0.55.x`.

## Phases

### Phase 1: Runtime subagent-mail debounce, `mailbox.send`-first reporting instructions, and `spawn_batch` T0 soft deprecation

Implement both settled capabilities (`(3819)` and `(3821)`) and their settled technical contracts (`(2926)`–`(2929)`) in a single coherent release slice:

1. **Runtime 5s subagent-mail debounce & early `turn_done` flush (`(3819)`, `(2926)`, `(2927)`):**
   - Export zero-side-effect `NamedQueueAutomatic` / `ReplyQueueAutomatic` peek helpers in `agents-plugin-tool/internal/wsmailbox/memstore.go` (reusing `visibleQueue`), add an optional peek interface on `LeadMailbox` (`agents-plugin-tool/internal/mcp/lead_mail.go`), and wake `LeadMailbox.watch` on `m.wake` while parked in `pause(leadMailRetryBackoff, w.claimed)` so non-child mail and `agent:<id>` `turn_done` reports arrive with `0s` latency instead of waiting up to `10s`.
   - Add a first-arrival-anchored `mailDebounceTimer` (`var subagentMailDebounce = 5 * time.Second`) in `agents-plugin-tool/internal/wsagent/` (`runner_conv.go`, `runner_conv_input.go`), applying the same gate during mid-turn `steersMail()`, explicitly flushing in `deliver()` for `ParentConversation` (`children.go:462-501`), bypassing debounce in `admitCollectionInputs` (`collection_delivery.go:205-207`), blocking `parkEligibleLocked` (`runner_park.go:368-390`) while debouncing, and stopping the timer cleanly on `conv.loop` `defer`, `release`, `close`/`closeDurable`, and `letGo`.
   - Add deterministic unit tests covering: (a) child mail delayed until debounce expires when child stays busy or `HeldTurn` holds `turn_done`, (b) early flush when `turn_done` arrives before `5s` for both `ParentLead` and `ParentConversation`, (c) immediate `0s` flush when peer or remote-owner mail arrives during the debounce window (verifying no 10s `LeadMailbox.watch` backoff stall), (d) fixed first-arrival anchor (no starvation under repeated child mail) and mid-turn coalesce, (e) lifecycle cleanup on `park`/`close`/`release`, and (f) updated `mail_routing_test.go` using the injectable test seam.

2. **`mailbox.send`-first reporting instructions (`(3819)`, `(2928)`):**
   - Replace the `mailbox.send` final-report prohibition in `agents-plugin-tool/internal/wsagent/runner_instructions.go:64-66` and align the affected `agents-plugin-wsflow/rsrc/` playbooks (`delegate-report.md`, `worker-stop-protocol.md`, `review-handler/review-handler.md`, `ticket-handler/ticket-handler.md`, `delegate-section.md`, `run-section.md`, `wsflow-guide/wsflow-guide.md`, `wsflow-guide-capabilities-and-flows.md`) so `mailbox.send`-capable subagents send structured `done`/`blocked`/`ask-user` reports via `mailbox.send` first and emit only a brief 1-line confirmation as final turn output, while keeping `mailbox: false` playbooks (`explore`, `web-research`, `whiteboard-explore`) final-output-only and respecting `ai-docs/manuals/shipped-surface-boundary.md`.
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and update pinned prompt tests (`agent_prompt_test.go`, `hosted_prompt_test.go`, `playbook_mailbox_test.go`, `agents-plugin-wsflow/tests/`).

3. **T0 soft-deprecation of `agent.spawn_batch` & `agent.collection_release` (`(3821)`, `(2929)`):**
   - Mark `spawn_batch` and `collection_release` `[Deprecated]` in `agents-plugin-tool/internal/mcp/toolsot/19_agent.d.ts:171-225`, regenerate `tools_generated.go` (`go generate ./internal/mcp`), and update `testdata/tools_golden.json`.
   - Filter both tools out of `filteredToolsFor` (`server_inventory.go:349-445`) and `codeModeVisibleTools` (`code_mode_catalog.go:183-258`) while retaining `leadToolNames`, `agents-plugin-wsflow/runtime.json:105-106`, `handleAgentTool`, and `doStaticPaths` (`do_tool.go:447-471`) so `tools/list`, `ws/call` discovery, `ws/doc`, and `ws/do` catalogs hide them while direct `tools/call`, `ws/call`, and `ws/do` calls remain functional and `runtime_capabilities` exact-match parity stays green.
   - Update catalog visibility tests and add tests verifying both tools are omitted from LLM discovery yet remain callable end-to-end and keep `runtime.json` exact-match parity intact.

4. **Verification gates:**
   - `go test -race -count=1 ./internal/wsmailbox/... ./internal/wsagent/... ./internal/mcp/... ./cmd/ws-mcp/...` (run heavy `-race` suites under `ws/exec.locked` per `policy.exec-locked-discipline`).
   - `go vet ./...` and `GOOS=windows go vet ./...` under `agents-plugin-tool/`.
   - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`.
   - `python3 -m unittest discover agents-plugin-wsflow/tests`.
   - Confirm `TestTestwaitRatchet` passes with zero new raw sleeps or unallowed timers.
