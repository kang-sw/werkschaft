---
title: "서브에이전트 메일 5초 디바운스·mailbox.send 우선 보고 및 spawn_batch 소프트 폐기"
sage-review-design: completed
sage-review-completeness: completed
related:
  - 261117-feat-ws-agent-tools-mailbox-routing
sage-review-design-reviewed: 25e97fd06e99fcaf
sage-review-completeness-reviewed: 25e97fd06e99fcaf
completed: 2026-12-14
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
  - Peer-lead mail (`relation == "peer"`), user/remote-chat mail (`relation == "remote"`; `mailRelation` at `agents-plugin-tool/internal/wsagent/agent_delivery.go#L112-L130` emits only `parent`/`child`/`peer`/`remote`/`""`, and `remote-owner`/`remote-room` appear only in `agents-plugin-tool/internal/wscompact/dialog.go:662`), parent mail, and system mail stay immediate (`0s` delay).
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
  - Update `runner_instructions.go:64-66` (already guarded on `slices.Contains(p.WSTools, "mailbox.send")`) and `agents-plugin-wsflow/rsrc/` report playbooks (`delegate-report.md`, `worker-stop-protocol.md`, `review-handler/review-handler.md`, `ticket-handler/ticket-handler.md`, plus guide/section docs `delegate-section.md`, `run-section.md`, `wsflow-guide/wsflow-guide.md`, `wsflow-guide-capabilities-and-flows.md`) to send the structured `done`/`blocked`/`ask-user` report via `mailbox.send` first and emit only a brief 1-line confirmation as final turn output; keep `mailbox: false` playbooks (`explore`, `web-research`, `whiteboard-explore`, `fresh-read-doc-auditor`, `fresh-reader-audit`; frontmatter `mailbox: false`) unchanged as final-output-only.
  - Rejected: repeating the full structured report verbatim in both `mailbox.send` and final turn output (doubles parent context tokens when both arrive together on early `turn_done` flush).

- **(2929) Hide `agent.spawn_batch` / `agent.collection_release` in `filteredToolsFor` + `codeModeVisibleTools` while keeping `leadToolNames`, `runtime.json`, and `ws/do` runtime bindings for `0.55.x` T0 parity:**
  - Filter `agent.spawn_batch` and `agent.collection_release` out of `filteredToolsFor` (`agents-plugin-tool/internal/mcp/server_inventory.go:354-445`) and `codeModeVisibleTools` (`agents-plugin-tool/internal/mcp/code_mode_catalog.go:183-258`), hiding them from `tools/list`, `ws/call` discovery, `ws/doc`, and `ws/do` TS/Tier-2 catalog text, while marking them `[Deprecated]` in `toolsot/19_agent.d.ts:171-225` and preserving `leadToolNames`, `agents-plugin-wsflow/runtime.json:105-106`, `handleAgentTool`, and `doStaticPaths` (`do_tool.go:447-471`) — matching the existing `legacyPiToolNames` T0 pattern.
  - Rejected: removing them from `leadToolNames` and `runtime.json` in `0.55.8` (`runtime.json` enforces `"runtime_capabilities": {"match": "exact"}` at `agents-plugin-tool/desktop/scripts/daemon-selection.cjs:118`, `cmd/ws-mcp/main_test.go:269-303`, and `agents-plugin-wsflow/tests/test_wsflow_runtime_contract.py:72-100`, which would break `0.55.7` launcher <-> `0.55.8` daemon T0 compatibility before `0.56.0`).

- **(2937) Runtime `mailbox.send`-first instruction defers to playbook-defined final-output contracts:**
  - The generic `runner_instructions.go:64-66` wording applies "unless your playbook defines its own final-output contract", so playbooks with their own compact output contracts (`ticket-reviewer-design` / `ticket-reviewer-completeness` "Return verdict text only", `code-reviewer.md:58` one-line status + artifact path, `ticket-classifier` / `ticket-selector` helpers) keep final-output delivery unchanged; the `done`/`blocked`/`ask-user` report playbooks listed in (2928) adopt `mailbox.send`-first.
  - Rejected: aligning every `mailbox.send`-holding playbook to `mailbox.send`-first (widens shipped-surface churn to verdict/helper playbooks whose outputs are already short; reviewers also forbid mutation tools) and leaving the generic wording unscoped (children receive conflicting directives).

- **(2938) 1-line final-output confirmation carries status and gist:**
  - The brief confirmation from (2928) must start with the report status (`done` / `blocked` / `ask-user`) plus a short gist, because `reportSummary` (`agent_delivery.go:22-34`) takes the first final-output line for `AgentChild.LastReport`, `compaction_snapshot.go:43`, `agent_tools.go:357`, and `session_state_bounds.go:134`.
  - Rejected: a bare "report sent" line (drops status from agent listings and post-compaction live-subagent state).

- **(2939) `compaction_idle_nudge.go:230-231` `mailChanged()` goes through the debounce gate:**
  - Child-only mail seen from the idle-nudge path arms the same first-arrival timer instead of draining; only `admitCollectionInputs` and `ParentConversation` `deliver()` bypass/flush explicitly.
  - Rejected: bypassing the gate in the nudge path (reintroduces the double wake the debounce removes; the 5s timer still bounds latency).

- **(2940) Split into three phases (runtime debounce, reporting instructions, soft deprecation):**
  - Phase 2 depends on Phase 1 (switching children to `mailbox.send`-first before the debounce lands would double-wake parents); Phase 3 is independent of both.
  - Rejected: one phase bundling three packages and the wsflow rsrc rewrite under a single verification gate (no per-capability completion boundary).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go)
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
  - Discovery/catalog tests in `agents-plugin-tool/internal/mcp/`: `code_mode_catalog_test.go:731,963,998-999`, `agent_tools_test.go:87`, `tool_catalog_test.go:340`, `tool_schema_size_test.go:177`, `do_tool_test.go:500`, `rig_studio_code_mode_test.go:193`, plus `agents-plugin-tool/cmd/ws-mcp/worker_tool_catalog_test.go` and the native-auto allowlist tests (`internal/mcp/native_auto_exec_test.go`, `cmd/ws-mcp/native_auto_test.go`), because `ClaudeNativeAutoAllowedTools` (`native_auto_tools.go:34-53`) derives from `filteredToolsFor` and the hidden tools therefore leave the Code-Mode-off lead `--allowedTools` list.
  - Existing `agent_batch` / `agent_collection` behavior tests must continue to pass while the handlers remain live in `0.55.x`.
- **Report admission hold stays as is:** the `04593eed5f` Bug B1 hold (report admission held while sibling open children, active exec, or compaction remain) is unchanged; the 5s debounce wake covers held `turn_done`, so this ticket does not depend on that commit's open policy ask.

## Prior Decisions

- 04593eed5f (2026-12-14, commit): "Bug B1: wsagent/runner_conv_input.go & children.go keep report admission held while sibling open children, active exec, or compaction remain active; policy ask (2892) stays open for owner decision." — bearing: constrains
- 41224756185 (2026-12-13, commit): "T0 compatibility: internal/mcp/server.go:533-545 already filters Code Mode direct discovery; ... No MCP tool, argument, wire format, or persistent store is changed" (runner_instructions.go child mailbox guidance) — bearing: constrains
- 8cf9f0068e (2026-11-16, commit): "the lead watch retries after ten seconds; successful Drain still wakes it immediately ... scheduling alone; no wire or on-disk representation changes" (lead_mail.go) — bearing: constrains
- 261117-feat-ws-agent-tools-mailbox-routing (2026-11-18, Result): "Completion mail is labelled `agent:<id>` ... The report head reads `[subagent id:<id> ...]`." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsmailbox/memstore.go, mcp/lead_mail.go, wsagent/{children,runner_conv_input,runner_park,runner_instructions}.go, mcp/{server_inventory,code_mode_catalog}.go, toolsot/19_agent.d.ts, agents-plugin-wsflow/rsrc/*.md |
| scope.surface | cross-module | wsmailbox, mcp, wsagent packages plus shipped wsflow rsrc playbooks |
| scope.new_public_symbol | yes | exported NamedQueueAutomatic / ReplyQueueAutomatic (absent in tree today: empty grep) |
| scope.new_type_contract | yes | optional LeadMailbox peek interface asserted on r.opts.Mail, like DrainRingOrdered at runner_conv_input.go#L39 |
| scope.test_surface | existing | wsagent/mail_routing_test.go, agent_prompt_test.go, mcp/code_mode_catalog_test.go; new tests also added |
| complexity.reuse_points | confirmed | visibleQueue (wsmailbox/queue_holds.go#L168), bgResumeGrace seam (wsagent/runner_events.go#L545), legacyPiToolNames pattern (mcp/pi_tools.go#L15) |
| complexity.side_effect_risk | high | delays parent wake across conv loop, parking, deliver(), collection admission, and lead watch |
| risk.correctness | high | timer lifecycle, early turn_done flush, and starvation races in the conv loop |
| risk.fit | moderate | follows existing grace-timer and legacy-hide patterns, but spans three packages |
| risk.test | high | timing-sensitive tests under TestTestwaitRatchet, plus many pinned prompt and catalog tests |
| risk.security_or_contract | moderate | T0 exact runtime_capabilities parity must hold; no wire or store change |

## Phases

Phase 2 depends on Phase 1 (do not land `mailbox.send`-first instructions before the parent debounce exists). Phase 3 is independent and may land in any order.

### Phase 1: Runtime 5s subagent-mail debounce and early `turn_done` flush

Implements `(3819)` runtime half, `(2926)`, `(2927)`, `(2939)`.

- Export zero-side-effect `NamedQueueAutomatic` / `ReplyQueueAutomatic` peek helpers in `agents-plugin-tool/internal/wsmailbox/memstore.go` (reusing `visibleQueue`, `queue_holds.go:168`).
- Add an optional peek interface on `LeadMailbox` (`agents-plugin-tool/internal/mcp/lead_mail.go`). `wsmailbox.Envelope` (`store.go:90-97`) has no relation field, so the peek returns each queued envelope's sender reply ID (as `mailSenderReplyID`, `lead_mail.go:287-308`, computes it) and `conv` classifies it with `Runner.mailRelation` (`agent_delivery.go:116-129`), all in memory. The `agent:<id>` completion envelope has empty `From`/`ReplyTo`, so its relation is `""` (not `child`) and it flushes immediately; this is the early `turn_done` flush for `ParentLead` parents.
- Delay `Drain` only when every visible queued envelope classifies as `child`; any non-child envelope (peer, remote, parent, `""`/system) flushes the whole queue at once, child mail included.
- Wake `LeadMailbox.watch` on `m.wake` while parked in `pause(leadMailRetryBackoff, w.claimed)` (`lead_mail.go:164-175`). A wake that fires between `changed()` (`lead_mail.go:168`) and `pause()` (`lead_mail.go:172`) must not be lost: make the wait level-triggered or re-enter `wsmailbox.Wait` on wake, so non-child mail never stalls for the 10s backoff.
- Add a first-arrival-anchored `mailDebounceTimer` (`var subagentMailDebounce = 5 * time.Second`, overridable test seam like `bgResumeGrace` at `runner_events.go:545`) in `agents-plugin-tool/internal/wsagent/` (`runner_conv.go`, `runner_conv_input.go`), gated inside `mailChanged`. Subsequent child mail does not reset it. Apply the same gate during mid-turn `steersMail()`.
- In `deliver()` for `ParentConversation` parents (`children.go:462-501`), inside `parent.do(...)`: stop the timer and drain queued child mail (`mailChanged`) before `takeReport`, so the structured `mailbox.send` report precedes the turn-end confirmation in the single wake.
- Keep `admitCollectionInputs` (`collection_delivery.go:205-207`) bypassing the debounce; route `compaction_idle_nudge.go:230-231` through the gate per `(2939)`.
- Block `parkEligibleLocked` (`runner_park.go:368-390`) while a debounce is armed; stop the timer cleanly on `conv.loop` `defer`, `release`, `close`/`closeDurable`, and `letGo`.
- Tests (deterministic, using the seam; any real 5s check goes under `//go:build timing`):
  - (a) child mail delayed until the timer fires while the child stays busy or `HeldTurn` holds `turn_done`;
  - (b) early flush when `turn_done` arrives before the timer, for both `ParentLead` and `ParentConversation`, with the `mailbox.send` report ordered before the turn-end confirmation;
  - (c) immediate flush when peer or remote (`relation == "remote"`) mail arrives during the window, including arrival in the `changed()`→`pause()` gap (no 10s `LeadMailbox.watch` stall);
  - (d) fixed first-arrival anchor under repeated child mail (no starvation) and mid-turn coalesce;
  - (e) timer cleanup on park/close/release/letGo;
  - (f) `mail_routing_test.go:41-67` (`TestMailIsSteeredIntoARunningTurnWithItsRelation`) updated by shortening `subagentMailDebounce` through the seam and asserting the relation-tagged steer after the debounce fires.
- Verification: `go test -race -count=1 ./internal/wsmailbox/... ./internal/wsagent/...` and the `lead_mail` tests under `./internal/mcp/...` (`-timeout 40m` for the full `./internal/mcp/...` race run, under `ws/exec.locked`), `go vet ./...` and `GOOS=windows go vet ./...` under `agents-plugin-tool/`, and `TestTestwaitRatchet` green with no new raw sleeps or unallowed timers.

### Result (25f83022ca) - 2026-12-14

- Landed in `9b8d977e2a` (spine), `0e22761964` (mcp), `25f83022ca` (wsagent).
- `wsmailbox`: exported in-memory `NamedQueueAutomatic` / `ReplyQueueAutomatic` peek helpers (claim nothing, no disk I/O).
- `mcp`: `LeadMailbox.PeekMailSenders` implements the new optional `wsagent.MailPeeker` (`""` for senderless/`agent:<id>`/remote/unresolvable senders, never `child`). `LeadMailbox.watch` holds one `m.wake` subscription for its lifetime and drains claim/wake signals right before `changed()`, so a wake in the `changed()`→`pause()` gap stays buffered and ends the pause early; failed-claim retries keep the 10s backoff.
- `wsagent` (`runner_mail_debounce.go`): `mailChanged` runs the `holdChildMail` gate first. When every peeked sender is `child`, it arms a first-arrival timer (`Options.mailDebounce`, default `subagentMailDebounce = 5s`) once and claims nothing; any other sender flushes the whole queue at once. The gate also applies mid-turn and on the idle-nudge path (no `compaction*.go` edits).
  - `flushMail` (bypass) is used by the timer fire, `admitCollectionInputs`, and the expiry unpark step.
  - `deliver()` calls `takeReportsWithMail`: a steerable running parent gets mail steered, then the reports. Otherwise held mail is claimed with `noKick` and placed in `Record.Reports` ahead of the new report texts, so one turn carries both, mail first. `mailInReports` keeps `heldSenders` refusal bookkeeping correct.
  - `parkEligibleLocked` refuses while the timer is armed. Expiry/worktree-release quiet checks use `mailWaitingLocked()` (watch signal or armed debounce; new worktree-release reason `mail_debounce`). The timer stops on loop exit, `release`, `finishClose` (shared tail of `closeIf`/`closeDurableIf`), and `letGo`.
- Tests: new `runner_mail_debounce_test.go` (hold until fire; early flush on system notice; idle and running `ParentConversation` hand-off with mail before report; peer/remote immediate flush; first-arrival anchor plus mid-turn coalesce; park block and stop on close/release/shutdown), `lead_mail_peek_test.go` (peek claims nothing, held entries skipped, wake/nudge ends pause, wake in the `changed()`→`pause()` gap kept), and `TestMailIsSteeredIntoARunningTurnWithItsRelation` updated to see the child steer only after the debounce fires. Timer control uses `Options.mailDebounce` plus a wrapped `Options.Timer`; no wall-clock waits.
- Verification (all under `agents-plugin-tool/`):
  - `go test -race -count=1 -timeout 75m -v ./internal/wsagent/...`: 399s, about 5,500 passes. Two failures, both environment crashes unrelated to this change: a `git init` segfault in `TestCheckoutReleaseStartingConversationIsLive`, and a ThreadSanitizer CHECK failure inside a `git rev-parse` subprocess in `TestCloseSlotConcurrentWakeNoRaceOrPanic`. Both pass with `-race -count=3` in isolation.
  - `go test -race -count=1 ./internal/wsmailbox/...`: ok.
  - `go test -race -count=1 -run 'TestLeadMailbox|TestMailbox|LeadMail' ./internal/mcp/`: ok.
  - `go vet ./...` and `GOOS=windows go vet ./...`: exit 0, 0 warnings.
  - `TestTestwaitRatchet`: ok.
  - `gofmt -l` on changed Go files: clean.
- Deferred to Phase 3's integrated run: full `./internal/mcp/...` race run.
- Not covered by dedicated tests (checked by reading the code only): durable-backend parent hand-off, the `heldSenders` refusal edge, and expiry/worktree-release quiet checks while armed.

### Phase 2: `mailbox.send`-first reporting instructions

Implements `(3819)` reporting half, `(2928)`, `(2937)`, `(2938)`. Requires Phase 1.

- Replace the `mailbox.send` final-report prohibition in `agents-plugin-tool/internal/wsagent/runner_instructions.go:64-66` (already guarded on `slices.Contains(p.WSTools, "mailbox.send")`) with `mailbox.send`-first wording scoped per `(2937)`: send the structured `done`/`blocked`/`ask-user` report to the direct parent via `mailbox.send`, then end with a 1-line final output that starts with the status and a short gist per `(2938)`.
- Align `agents-plugin-wsflow/rsrc/` report playbooks and guides: `delegate-report.md`, `worker-stop-protocol.md`, `review-handler/review-handler.md`, `ticket-handler/ticket-handler.md`, `delegate-section.md`, `run-section.md`, `wsflow-guide/wsflow-guide.md`, `wsflow-guide-capabilities-and-flows.md`. Leave `mailbox: false` playbooks (`explore`, `web-research`, `whiteboard-explore`, `fresh-read-doc-auditor`, `fresh-reader-audit`) and the own-contract playbooks named in `(2937)` final-output-only. Keep all text project-neutral per `ai-docs/manuals/shipped-surface-boundary.md`.
- Regenerate `agents-plugin-wsflow/rsrc/manifest.json` (`python3 agents-plugin-tool/scripts/generate-package-assets.py --regen-manifest`) and update the pinned prompt tests (`agent_prompt_test.go:45,73`, `hosted_prompt_test.go:313`, `playbook_mailbox_test.go:108`) and `agents-plugin-wsflow/tests/`.
- Verification: `go test -race -count=1 ./internal/wsagent/...`, `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`, `python3 -m unittest discover agents-plugin-wsflow/tests`.

### Result (cf36545019) - 2026-12-14

- Landed in `0dd46dece8` (runtime instruction) and `cf36545019` (wsflow prose).
- `runner_instructions.go`: the child `mailbox.send` guidance (same `rec.Parent != nil && mailbox.send` guard) now reads: "Unless your playbook defines its own final-output contract, send your structured `done`, `blocked`, or `ask-user` report to your parent with `mailbox.send` first, then end your turn with a one-line final output that starts with that status and a short gist; your final output also reaches your parent automatically, so do not repeat the report there. Use `mailbox.send` for mid-turn updates or non-final questions while continuing work." The pinned literals in `agent_prompt_test.go`, `hosted_prompt_test.go`, and `playbook_mailbox_test.go` were updated. No other copy of the old phrases exists under `agents-plugin-tool/`.
- `agents-plugin-wsflow/rsrc/`: the producer side (`delegate-report.md`, `worker-stop-protocol.md`) now sends the report block with `mailbox.send` first, then a one-line status+gist final output. Without `mailbox.send` or a parent mailbox address, the full report is still the final output. The consumer side (`delegate-section.md`, `run-section.md`, `review-handler/review-handler.md`) reads the mailed report for the structured fields and falls back to the final output; `manifest.json` was regenerated.
- Left unchanged because no passage contradicted the new contract: `ticket-handler.md` (its children define their own verdict/output contracts), `wsflow-guide/wsflow-guide.md` (own `## Report shape` final-output contract), and `wsflow-guide-capabilities-and-flows.md` (it only describes parent-to-child follow-ups). The `mailbox: false` and own-contract playbooks are unchanged as decided.
- Verification (under `agents-plugin-tool/` unless noted):
  - `go test -race -count=1 -timeout 60m ./internal/wsagent/...` at `cf36545019`: 389s. Two failures, both environment-only: a `git rev-parse` segfault in `TestCapabilityGrantPendingRestartBeforeLaunch`, and `TestPhase3ClaudeSlotPreflightTranscriptMigrationAnd2aRejection` reading `auth_unreadable`. Both pass with `-race -count=3` in isolation.
  - `go test -count=1 -run 'Prompt|Mailbox|Instruction|Hosted' ./internal/wsagent/`: ok.
  - From the repo root: `python3 agents-plugin-tool/scripts/generate-package-assets.py --check` exit 0; `python3 -m unittest discover agents-plugin-wsflow/tests` ran 251 tests, OK (5 skipped).
  - `go vet ./...` and `GOOS=windows go vet ./...`: exit 0. `TestTestwaitRatchet`: ok. `gofmt -l` on changed Go files: clean.
- Note: other parent playbooks (`review-section.md`, `lead-ship`, `lead-mockup`, `ticket-worker-elevated`) don't forbid mailed reports but don't mention them either; the runtime delivers the mail ahead of the turn report in the same wake.

### Phase 3: T0 soft deprecation of `agent.spawn_batch` and `agent.collection_release`

Implements `(3821)`, `(2929)`. Independent of Phases 1-2.

- Mark both tools `[Deprecated]` (pointing to `agent.spawn` / `agent.spawn_playbook`) in `agents-plugin-tool/internal/mcp/toolsot/19_agent.d.ts:171-225`, regenerate `tools_generated.go` (`go generate ./internal/mcp`), and update `testdata/tools_golden.json`.
- Filter both tools out of `filteredToolsFor` (`server_inventory.go:354-445`) and `codeModeVisibleTools` (`code_mode_catalog.go:183-258`); retain `leadToolNames`, `agents-plugin-wsflow/runtime.json:105-106`, `handleAgentTool`, and `doStaticPaths` (`do_tool.go:447-471`).
- Expected visibility after the change: absent from `tools/list`, `ws/call` discovery, the `ws/do` TS catalog and Tier-2 list, and the Code-Mode-off native-auto `--allowedTools` list; `ws/doc({tool: "agent.spawn_batch"})` returns not-found (`doc_tool.go:120`), as `(2929)` decides; direct `tools/call`, `ws/call`, and `ws/do` invocations still dispatch with unchanged behavior.
- Update the pinned discovery/catalog and native-auto tests listed in `## Constraints` so their assertions expect absence, and add tests that both tools are omitted from discovery yet callable end-to-end, with `runtime.json` exact-match `runtime_capabilities` parity intact. Existing `agent_batch` / `agent_collection` behavior tests must still pass.
- Verification: `go test -race -count=1 -timeout 40m ./internal/mcp/... ./cmd/ws-mcp/...` under `ws/exec.locked`, `go vet ./...` and `GOOS=windows go vet ./...`, `python3 -m unittest discover agents-plugin-wsflow/tests` (runtime contract test).

### Result (fc093c998c) - 2026-12-14

- Landed in `ce577cb0e9` (deprecation and hide) and `fc093c998c` (test and golden alignment found by the integrated run).
- `toolsot/19_agent.d.ts`: both tools' description and brief start with `[Deprecated] Use agent.spawn or agent.spawn_playbook instead`. Argument schemas are unchanged. `tools_generated.go`, `testdata/tools_golden.json`, and `testdata/return-shapes/baseline.json` were regenerated; only these two tools' entries changed.
- `agent_batch.go`: `deprecatedHiddenToolNames` / `isDeprecatedHiddenTool` ("callable through 0.55.x; removed in 0.56.0"). It is filtered in `filteredToolsFor` (tools/list, `ws/call` discovery, `ws/doc`, native-auto `--allowedTools`) and `codeModeVisibleTools` (`ws/do` TS catalog and Tier-2 list). It is kept separate from `permanentlyHiddenTool`, so `leadToolNames`, `runtime.json`, `handleAgentTool` dispatch, and `doStaticPaths` stay unchanged (exact `runtime_capabilities` parity).
- Tests: new `agent_batch_deprecation_test.go`. It proves both tools are absent from tools/list, `ws/call` list and schema lookup, `ws/doc` (not found), the Code Mode catalog, and the native-auto allowlist, yet still dispatch through direct `tools/call`, `ws/call`, and `ws/do`. It also checks that `LeadToolNamesFromEnv` and `runtime.json` still list both tools. Updated: `agent_tools_test.go`, `code_mode_catalog_test.go`, `tool_schema_size_test.go`, and `cmd/ws-mcp/agent_mcp_test.go` (Code-Mode-off worker list 65 -> 63). The other pinned tests named in Constraints needed no change.
- The integrated run also caught Phase 2 prose drift, fixed in `fc093c998c`: harness-wording goldens regenerated (`WS_REGEN_HARNESS_WORDING_GOLDEN=1`), and `delegate-report.md` switched to bare `mailbox.send` so its body renders verbatim, which `TestPlaybookRenderDelegateReportFloor` requires.
- Verification (under `agents-plugin-tool/`):
  - `go test -race -count=1 -timeout 60m ./internal/mcp/... ./cmd/ws-mcp/...` at `f4cbc1d718`: 1878s. It found the five failures above. Four were fixed in `fc093c998c` and pass on rerun (`-race`, targeted: `TestHarnessWordingGolden`, `TestPlaybookRenderDelegateReportFloor`, `TestWorkflowManualViewGoldens`, `TestDeprecatedBatchTools*`, `TestPlaybookGolden*`, `TestAgentMCPHostedWorkerDescriptorThroughProxy`, `TestWorkerToolCatalog*`, `TestNativeAuto*`).
  - The fifth, `TestWerkRejoinsAuthenticatedExecAcrossDaemonReplacement:446`, was already failing on develop; `.done/261212-feat-exec-hud-incremental-updates` records 4/5 failures there under `-race`. It still fails with the debounce gate disabled.
  - `internal/mcp/toolgen`: ok.
  - `go vet ./...` and `GOOS=windows go vet ./...`: exit 0. `python3 -m unittest discover agents-plugin-wsflow/tests`: 251 tests OK (5 skipped). `generate-package-assets.py --check`: exit 0.
- Not rerun: the full `./internal/mcp/...` race suite after `fc093c998c`. That commit changes only test files, goldens, and one rsrc sentence; the affected tests were rerun as listed above.


## Resolution (2026-12-14)

5s child-mail debounce with early turn-report flush, mailbox.send-first child reports, and T0 hide of agent.spawn_batch/agent.collection_release landed with per-phase Results.
