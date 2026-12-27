---
title: "유저 메시지 라우터 유휴 판정·확인 프롬프트·바쁜 보드 바이패스 (7312)=b 정렬"
related:
  261216-feat-user-message-ephemeral-pre-router: prior decision ((5430)=a idle-only board sidecar ownership)
  261222-bug-whiteboard-first-pre-router-explore-admission: partially superseded (narrows blanket boardIdle child/exec freeze under (9829)=a)
  261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff: governing contract ((7312)=b route all normal sends except direct steer)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 8bb999c3462643c6
sage-review-completeness-reviewed: 8bb999c3462643c6
promoted: 2026-12-27
completed: 2026-12-27
---

# Align User-Message Router Idle Gate, Confirmation Prompt, and Busy-Board Bypass with (7312)=b

## Background

During live whiteboard dogfooding on 2026-12-27, the Owner observed that the user-message router (`sidecar-pre`) did not run on several consecutive `<wb:answers>` submissions and asked whether conditional skip logic still remained despite prior agreement `(7312)=b` ("direct steer = Lead; all other normal sends via pre-router").

Cross-checking closed whiteboard records (`erouter-sticky-header-scroll`), `.done/` tickets, commit history, and `agents-plugin-tool/internal/wsagent/` confirmed that while old heuristic entry skips (stoplist, substring, attachment) were removed in `51b9374869`, three concrete implementation divergences remained:

1. **Idle Leads with background work.** `3ace814dac` introduced `ownsLiveExec()`. The sidecar settings guard added in `69335af0d7` uses it for `POST /agents/<id>/settings` with `whiteboard_sidecar` (`wsagent/http.go#L35`, `http.go#L757-L773`, `board_sidecar_settings.go#L118-L125`). `0b38c86057` applied the settings guard and a resident-child check to routing. Today either an owned live exec or a broad-active direct child can suppress both sidecar offers for an otherwise idle Lead (`router_board.go#L92-L116`, `router_board.go#L163-L172`, `spawn.go#L948-L1028`).
2. **Confirmations.** `261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff` lines 67 and 124 explicitly require confirmations to go to `lead`. `router_classifier.go#L16-L20` implements that rule. The same ticket preserves structured board delivery at line 73. `router_board.go#L122-L146` offers `sidecar-pre` for recording and forwarding answers, while `router_context.go#L111-L126` omits the `routerQuery.Board` flag from the prompt.
3. **Busy-board bypass.** `32bb94e3df` tested zero classifier calls for busy structured input. `51b9374869` changed the former unconditional no-target return to the current conditional bypass (`router_classifier.go#L67-L81`). `routerRequest` sets `Board` on eligible chips, topics, close requests, mentions and `<wb:` markup when a board handler is registered (`router.go#L289-L326`, `router.go#L346`). These inputs cannot offer Explore (`router_context.go#L40-L45`). With no sidecar target, the early return skips the Lead delivery choice even during an open turn. The exception list in the 261224 ticket at line 40 omits this bypass.

Static concurrency tracing also identified two safety invariants required when relaxing idle gating:
- **Board-writing sub-leads.** `agent.spawn_playbook` rejects `sublead` (`mcp/agent_playbook.go#L218-L220`). `playbook.render` mints a separate marked key and emits display metadata (`mcp/playbook_render.go#L370-L402`, `mcp/playbook_render.go#L437-L441`, `agents-plugin-wsflow/rsrc/ship-handler/ship-handler.md#L5`). `agent.spawn` parses the system prompt into `SpawnSpec.Role` and `Record.Role` (`wsagent/agent_spawn.go#L160-L179`, `wsagent/agent_spawn.go#L234-L240`, `spawn.go#L169`). Legacy or unmarked records can have empty display metadata (`record.go#L312-L321`). MCP resolves the key marker up the parent chain (`mcp/session_sublead.go#L110-L131`, `mcp/server_inventory.go#L667-L699`). A status write sets `StatusAuthor` outside sidecar admission (`mcp/whiteboard_tools.go#L274-L286`, `mcp/whiteboard_sidecar_test.go#L356-L375`).
- **Unpin wakeup.** A pin masks inbox, mail and harness events while loop requests remain live. Closing `done` re-enables those channels (`runner_conv.go#L1259-L1266`, `runner_conv.go#L1296-L1311`). Reports can be appended before a blocked kick (`children.go#L766-L768`, `children.go#L810-L813`, `runner_conv_input.go#L380`). `settle` signals only after a published pre-route forward. Direct settlement returns earlier and `unpin` only clears the pointer and closes `done` (`router_board.go#L190-L193`, `router_board.go#L397-L417`). This leaves a report-only missed-wakeup window.

## Decisions

- **(9829)=a (confirmed 2026-12-27):** Target `develop` (`0.57.1`; `release/0.57.0` untouched) to align the three router/board-sidecar implementation divergences with `(7312)=b` while preserving Lead turn and whiteboard-write exclusivity (`(5430)=a`). Explicitly supersedes the blanket prohibition against relaxing `boardIdle()` for unrelated background children/exec jobs in `261222-bug-whiteboard-first-pre-router-explore-admission` (`(6455)=a`, constraint line 92) strictly for non-conflicting background work while the Lead itself is idle; does **not** reopen busy-Lead concurrent board writes.
  - **Rejected:** Overriding `(5430)=a` / `(6455)=a` to allow concurrent board writes while the Lead is mid-turn (`(9829)=b`); leaving all three divergences untouched (`(9829)=c`).
- **(9830)=a (confirmed 2026-12-27):** Relax **both** `sidecar-pre` and `sidecar-direct` under one unified idle-Lead + single-writer routing predicate (same pin and unpin-wakeup safety model; consistent UX whenever the Lead is idle while non-writer children or post-bind exec jobs run).
  - **Rejected:** Relaxing `sidecar-pre` only while keeping `sidecar-direct` blocked during child/exec activity (`(9830)=b`).
- **(9831)=a (confirmed 2026-12-27):** Remove `query.Board` from the 0-LLM early-return in `router_classifier.go:70` so structured board input arriving while the Lead is busy enters the classifier (`targets={lead}`) and can select `lead_delivery: follow_up | steer` (already wired in `router_classifier.go:122-134,233` and `router_delivery.go:39-49`, preserving the answer journal), fully restoring `(7312)=b` and `(7306)=a`.
  - **Rejected:** Keeping busy board input deterministic `follow_up` with 0 LLM calls as a recorded `(7312)=b` exception (`(9831)=b`).
  - **Scope of supersession.** (9831) supersedes the busy structured-input bypass recorded in `51b9374869` and tested in `32bb94e3df`. The Lead retains ownership under (5430). The current Lead route and verdict branches are at `router_classifier.go#L133-L142` and `router_classifier.go#L222-L233`. Under (7306)=a, normal sends can select follow-up or steer across harnesses. Explicit steer bypasses this choice and turn-replacing harnesses use the conservative prompt rule (`261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff`, Decisions, line 29 and `router_classifier.go#L19`).
- **(9832)=ok (confirmed 2026-12-27):** Keep `boardModeBusy()` unchanged for settings toggle, `State.WhiteboardSidecarBusy`, bound sidecar child, and replacement; introduce dedicated routing predicates (`boardRouteBusy` / `boardRouteIdle`) applied consistently across all three router sites (`router_board.go:100,166,211`) that drop `ownsLiveExec()` (while keeping the pre-bind unbound exec refusal) and blanket `hasActiveResidentChild()`, continue blocking active board-writing sub-lead children (`role: sublead`, e.g., `ship-handler`) and active `wb_executor` / `board_request`, retain the existing 60s single-flight pin without mid-write cancellation, and call `signalInbox()` in `unpin()` (`router_board.go:190-193`) so loop-side `Record.Reports` appended while pinned are never stranded.
  - The `wb_executor` and `board_request` labels refer to the shared executor reservation and `Record.BoardSidecarRequest` (`mcp/whiteboard_router.go#L36-L60`, `wsagent/record.go#L127`). The minute timer starts after worker spawn (`router_board.go#L359-L376`).
  - **Rejected:** Modifying `boardModeBusy()` globally (would also permit mode toggle / harness rotation during live exec); preemptive mid-write sidecar cancellation (partial board-mutation risk).
- **(9833)=ok (confirmed 2026-12-27):** Reword `router_classifier.go:17` so confirmations/approvals (`ok`, `yes`, etc.) never route to `explore` or `sidecar-direct`, while explicitly permitting structured whiteboard answers (`<wb:answers>`, including `ok` checks and mixed batches) to route to `sidecar-pre` when offered (keeping plain chat stop/cancel/ambiguous confirmations on `lead`), and add explicit `"board": true` to the `routerPrompt` JSON payload (`router_context.go:111-126`).
  - **Rejected:** Relying solely on raw `<wb:...>` text inference in the tiny classifier prompt without an explicit `board` JSON boolean.
  - **Scope of supersession.** (9833) supersedes the 261224 Lead-only confirmation instruction only for structured answers forwarded by `sidecar-pre`. A batch of board answers differs from mixed read/write intent. A `mixed: true` verdict or confidence below high still selects Lead follow-up (`router_classifier.go#L222-L233`).
- **(9834)=ok (confirmed 2026-12-27):** Keep loopback-only HTTP routing (`wsdashboard/router_http.go:93-95`, `access.go:319-331`) strictly unchanged for local execution-authority / CSRF security, and keep unlisted non-composer direct-fetch buttons (`wsdashboard/assets/dashboard-locks-panel.js:386-399`, `dashboard-composer-ucmd*.js`) out of scope for this Go router alignment ticket.
  - **Rejected:** Opening LAN routing; widening this Go `wsagent` ticket into frontend JS button refactors.
- **(9835)=ok (confirmed 2026-12-27):** Compatibility tier **`T0` (transparent)** per `ai-docs/manuals/release-compatibility.md` (Row 83 at line 234, pre-router precedent; `261222` ticket `:148`) — zero MCP tool/argument, `/mcp` hello, durable store, tracker event, config/manifest, or `State.WhiteboardSidecarBusy` contract changes (patch-safe for `develop` `0.57.1`). Standalone actionable `bug` ticket `261227-bug-erouter-sidecar-idle-and-board-alignment` for promotion to `ready/` via `ticket-handler`.
- **(9836) [announced, auto-confirmed] Active writers at any resident depth.** (9830) and (9832) cover an active sub-lead with access to the same board even below a non-writing child. A nested key can write to the top-level board (`mcp/session_sublead.go#L110-L131`, `mcp/whiteboard_sublead_test.go#L85-L108`).
- **(9837) [announced, auto-confirmed] Unknown writer capability.** Under (9832) and the Phase 1 no-false-negative requirement, retain the existing `board_busy` refusal for an active resident whose board-writing capability cannot be ruled out. This can keep an unidentifiable non-writer blocked. A known non-writer remains eligible under (9830) even with an empty display role. The bundled `explore` frontmatter has no `role` field (`agents-plugin-wsflow/rsrc/explore/explore.md#L1-L13`).
- **(9838) [technical, auto-confirmed] Resident routing evidence.** Use the resident `Record.Playbook` and `Record.Role` pair at both checks. For an active descendant, a trimmed, case-insensitive `sublead` role refuses. A recorded playbook stem with a different or empty role identifies a non-writer for this routing check (`agent_spawn.go#L172-L179`, `agent_spawn_test.go#L322-L354`). Missing playbook identity stays unknown under (9837). These fields never grant MCP permissions or override executor and bound-child guards (`mcp/agent_playbook_meta_test.go#L13-L70`).
  - **Rejected:** Looking up the MCP marker in the pin callback. `PageInput` owns `wmu` and the loop callback cannot call the store (`router_board.go#L174-L188`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- The ship-handler playbook and dashboard assets are evidence and exclusions only. The convention list does not add edit targets.
- **Implementation manuals (`AGENTS.md`):**
  - `ai-docs/manuals/release-compatibility.md` (T0 transparent)
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/shipped-surface-boundary.md` (if any shipped text is touched; none expected)
- **Branch boundary:** `develop` (`0.57.1`) only; zero edits to `release/0.57.0`.
- **`boardModeBusy` contract preservation:** Keep `boardModeBusy()` unchanged for settings toggle (`POST /agents/<id>/settings`), UI state (`State.WhiteboardSidecarBusy`), bound sidecar child checks, and replacement (`wsagent/board_sidecar_settings.go`, `wsagent/board_sidecar_replacement.go`).
- **Lead-turn & single-writer invariants:** Active Lead turn, starting, compaction, loop busy, `bgTasks`, `hasRunningNativeAgents()`, pending approvals, open turn, active `Record.BoardSidecarRequest` / `boundBoardSidecarBusy`, active board-writing sub-lead children (`role: sublead`), queued input/mail, pending kicks/reports/steers/claims, mail debounce, quota continuation, non-empty inbox/claim directory, and pre-bind unbound exec state (`exec_lifecycle.go:593-601, exec_cutover.go:277-279`) must continue refusing board sidecar admission.
- **Out of scope (confirmed `(9834)=ok`):**
  - Concurrent board mutations while the Lead itself is mid-turn (`(9829)=a`, `(5430)=a`).
  - LAN / non-local viewer HTTP routing (`wsdashboard/router_http.go:93-95`).
  - Non-composer direct-fetch UI buttons (`wsdashboard/assets/dashboard-locks-panel.js:386-399`, `dashboard-composer-ucmd-render.js:480`, `dashboard-composer-ucmd.js:239`).
- **Performance / cost awareness:** Relaxed idle admission increases medium-tier whiteboard-executor spawns (`router_board.go:70-78`) during child/exec activity, and busy-board classifier entry (`(9831)=a`) adds one tiny-model call and up to the shared classifier deadline in send latency (`preRouterBudget`, five minutes before any earlier caller deadline, `router.go#L15`, `router.go#L363`) on busy board sends (with AGY `replaces_turn` when `steer` is chosen). Keep hot paths bounded and allocation-clean per `performance.md`.
- **Testing rules:** Follow `ai-docs/manuals/testing.md` (use `wstestutil.Wait*`, no raw sleeps, preserve `TestWindowsTestStaticGuards` and `TestTestwaitRatchet`).

## Prior Decisions

- 1094540987 (2026-12-27, commit): "dismissRouter runs after publish and before the streams are notified" — bearing: constrains
- 261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff (2026-12-24, Decisions): "all other normal sends = always via pre-router" — bearing: supports
- 261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff (2026-12-24, Constraints): "always route to `lead` (never `explore`)" — bearing: contradiction-candidate
- 51b9374869 (2026-12-24, commit): "With no non-Lead target, only ordinary (non-board) input to a busy Lead still runs the classifier for a delivery decision" — bearing: contradiction-candidate
- 02d54b5ed7 (2026-12-23, commit): "ordinary skips/cancellations/low-confidence never do" — bearing: constrains
- 261222-bug-whiteboard-first-pre-router-explore-admission (2026-12-22, Constraints): "Do NOT relax `boardIdle()` / `boardModeBusy()` or `(5430)=a` idle-only sidecar ownership" — bearing: contradiction-candidate
- 0b38c86057 (2026-12-17, commit): "A nonblocking loop admission avoids waiting behind loop work that needs that lock." — bearing: constrains
- 261216-feat-user-message-ephemeral-pre-router (2026-12-16, Decisions): "Both `sidecar-pre` and `sidecar-direct` activate ONLY when the Lead is `idle`" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/{router_board,board_sidecar_settings,spawn,router_classifier,router_context}.go and Go tests |
| scope.surface | internal | Unexported wsagent admission predicates and classifier input. Existing BoardRouteExecution, LeadPageRoute and CommitLead contracts remain in place. |
| scope.new_public_symbol | no | Phase 1 names boardRouteBusy and boardRouteIdle, both package-private. |
| scope.new_type_contract | yes | Private classifier JSON adds the optional board boolean to the anonymous routerPrompt payload at router_context.go#L111-L126. |
| scope.test_surface | existing | router_board_admission_test.go#L189-L238 and router_board_admission_test.go#L484-L523, board_sidecar_settings_test.go#L470-L505, router_delivery_test.go#L50-L106, router_context_test.go#L32-L72 |
| complexity.reuse_points | confirmed | exec_cutover.go#L277-L279 execUnbound, spawn.go#L948-L1028 residentKids and activeForParentBoth, runner_conv.go#L1090-L1097 signalInbox, router_delivery.go#L39-L64 SteerAtCommit |
| complexity.side_effect_risk | high | Routing can admit a writer during other work, wake deferred reports and select turn-replacing steer on busy input. |
| risk.correctness | high | The pin is granted on the loop after reservation. Direct settlement skips forward publication and its wakeup (router_board.go#L228-L262 and router_board.go#L397-L417). |
| risk.fit | moderate | Routing and mode changes share boardModeBusy today. Bound child and replacement checks still require its original semantics (board_sidecar_settings.go#L80-L108, board_sidecar_replacement.go#L78-L85). |
| risk.test | high | TestRouterBoardPinnedLead queues a Send. A report-only wake needs separate coverage, as do pre-bind refusal, competing writers and both Lead delivery modes. |
| risk.security_or_contract | high | Record.Role is display metadata. MCP verifies a separate sublead marker for StatusAuthor writes. Preserve single-writer ownership, loopback access and the answer journal under T0. |

## Phases

### Phase 1: Align Router Idle Gating, Confirmation Prompt, and Busy-Board Routing

**Intended behavior:**
1. **Dedicated routing idle predicate (`wsagent/router_board.go`, `wsagent/board_sidecar_settings.go`, `wsagent/spawn.go`, `wsagent/exec_lifecycle.go`):**
   - Keep `boardModeBusy()` unchanged for settings toggle (`board_sidecar_settings.go:25,46,86,107,111-125`), `State.WhiteboardSidecarBusy`, bound sidecar child checks, and replacement (`board_sidecar_replacement.go:79`).
   - Add dedicated routing busy/idle predicates (`boardRouteBusy` / `boardRouteIdle`) and apply them consistently at ALL THREE router sites (`router_board.go:100` target offer, `:166` idle check called at `:109` and `:182`, and `:211` admission) for **both `sidecar-pre` and `sidecar-direct`** (`(9830)=a`):
     - Drop `ownsLiveExec()` from routing while retaining pre-bind refusal. `Runner.execUnbound()` checks `deferred && !bound` (`exec_cutover.go#L277-L279`, `exec_lifecycle.go#L167-L194`, `exec_lifecycle.go#L593-L601`). `canKick` checks binding for durable or processless cases (`runner_conv_input.go#L396-L405`).
     - Replace the routing use of `hasActiveResidentChild()` with the active board-writer check from (9832). The existing helper scans the direct parent bucket (`spawn.go#L993-L1028`) and also has a test caller (`active_time_test.go#L437`). Cover the actual render-and-spawn path for `role: sublead` without false negatives. `Record.Role` is display metadata, while the separate MCP marker controls status access as described in Background. Preserve the shared `ReserveBoardRoute` / `ErrRouterBoardBusy` guard (`mcp/whiteboard_router.go#L36-L60`) and `boundBoardSidecarBusy` rechecks (`router_board.go#L211`, `router_board.go#L290`). Walk active writer candidates across resident descendants, including below non-writers. Apply (9836)–(9838) at offer and pin recheck using resident data without a session-store lookup. Keep unknown cases on the existing `board_busy` path (`router_diagnostics.go#L53`, `router_board.go#L113-L116`).
     - Retain strict refusal for active Lead turn, starting, compaction, loop busy, `bgTasks`, `hasRunningNativeAgents()`, approvals, open turn, active `Record.BoardSidecarRequest` (`board_sidecar_request`, `record.go#L127`), queued input/mail, pending kicks/reports/steers/claims, mail debounce, quota continuation, and non-empty inbox/claim directory.
     - Retain the nonblocking single-flight pin through settlement and the existing one-minute worker receipt timeout after spawn (`router_board.go#L177-L188`, `router_board.go#L315-L329`, `router_board.go#L359-L376`). Background work does not cancel an admitted write. Document the admission boundary in the predicate comment. The pin masks the Lead's own channels (`runner_conv.go#L1259-L1266`). A sub-lead starting or waking after admission can still post status through the separate MCP path (`mcp/whiteboard_tools.go#L274-L286`). The shared executor reservation and no-cancellation rule in (9832) remain in force.
   - In `unpin()` (`router_board.go:190-193`), call `signalInbox()` so loop-side `Record.Reports` appended while pinned (alarms, supervisor, meeting delivery, whiteboard audit) can be processed promptly after either route releases the pin. `signalInbox` coalesces notifications (`runner_conv.go#L1090-L1097`).
2. **Classifier confirmation rule & structured `board` hint (`wsagent/router_classifier.go`, `wsagent/router_context.go`):**
   - Update `router_classifier.go:17` so confirmations/approvals (`ok`, `yes`, etc.) never route to an explorer or `sidecar-direct`, while explicitly permitting structured whiteboard answers (`<wb:answers>`, including `ok` checks and mixed batches) to route to `sidecar-pre` when `sidecar-pre` is offered (keeping plain chat stop/cancel/ambiguous confirmations on `lead`).
   - Add an explicit `"board": true` boolean field (`omitempty` when false) to the classifier prompt JSON in `router_context.go:111-126` so the tiny classifier model directly observes `query.Board`.
3. **Busy-Lead structured board classifier entry (`wsagent/router_classifier.go`, `wsagent/router_board_admission_test.go`):**
   - Remove `query.Board` from the 0-LLM early-return in `router_classifier.go:67-70` and retire its bypass comment. Keep `len(targets) == 0 && (exploreErr != nil || !c.routerLeadState().busy)`, so eligible structured board input arriving while `c.turn || c.rec.TurnOpen` (`router_context.go#L85-L93`) enters the classifier with `targets={lead}` and selects `lead_delivery: follow_up | steer` (preserving the answer journal via `SteerAtCommit` / `CommitLead`). Idle sessions with zero non-lead targets (e.g., sidecar disabled) still bypass cleanly (`!busy`).

**Verification expectations:**
- Add/update Go unit & race tests in `agents-plugin-tool/internal/wsagent/`:
  1. Idle Lead with an active read-only/non-writer resident child (`explore`, `ops-runner`, `ticket-worker`) admits both `sidecar-pre` and `sidecar-direct`.
  2. Idle Lead with an active post-bind live exec job admits both `sidecar-pre` and `sidecar-direct`, while pre-bind unbound exec still refuses AND `boardModeBusy` settings toggle still refuses live exec (`board_sidecar_settings_test.go`).
  3. Active board-writing sub-lead children from the render-and-spawn path and active executor reservations or bound `BoardSidecarRequest` still refuse both sidecar routes. Keep `TestRouterBoardAdmissionFallback` coverage for held and claimed input. Include a nested active writer below a non-writer and an unmarked active child of unknown capability (both refuse with `board_busy`). Contrast these with item 1's known non-writing `explore` child with an empty role.
  4. Loop-side `Record.Reports` and child-mail wakeups arriving while pinned are deferred during the pin and trigger a prompt Lead wakeup immediately after `unpin()` (tested for both `sidecar-pre` and `sidecar-direct`, zero deadlock, zero missed kick).
  5. Check `"board": true` for structured input and omission for ordinary input. Include structured `ok` and multi-answer batches alongside plain confirmations (`router_classifier_test.go#L48-L53`). Review the prompt against (9833) without pinning prose in tests (`testing.md#L232-L249`). Replace the busy zero-call assertions in `TestRouterWhiteboardFirstStructuredBusyBypassesAndIdleBoardPreOnly` (`router_board_admission_test.go#L484-L523`). Keep all five input forms and the idle pre-only case. Check Lead-only targets and `SteerAtCommit` for `follow_up` and `steer`. For journaled input, verify one replay via `CommitLead` (`wsdashboard/router_http.go#L177-L181`, `wsinbox/router.go#L130-L141`, `TestRouterStagingLeadBoardJournal`, `TestRouterCommitLeadSteer`).
  6. From `agents-plugin-tool/`, run targeted `go test -race -count=1 -run '^Test(RouterBoard|RouterWhiteboardFirst|RouterLead|RouterContext|RouterClassifier|BoardSidecar|ExecJobsDeferredUntilBound)' ./internal/wsagent` including any additional touched tests. Run `go test -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$' ./internal/wstestutil` and `go test -run '^(TestRouterStagingLeadBoardJournal|TestRouterCommitLeadSteer)$' ./internal/wsdashboard ./internal/wsinbox`. Keep the full `go test -race ./internal/wsagent/...` pass for explicit lead approval or a release/opt-in run per `testing.md#L512-L524`.

### Result (2fc674f3c0) - 2026-12-27

Both board routes now admit an idle Lead with bound exec jobs or known non-writing children. Offer and pin check resident descendants, including those below parked or closed parents. An unbound inventory, an active descendant without a playbook identity, an active sub-lead or a reserved executor still prevents admission. The settings, replacement and bound-child guards keep their original behavior. Releasing the pin wakes the Lead even when only a report arrived during the write.

Structured board input sets the private `board` flag. The classifier may send structured confirmations and batches to an offered `sidecar-pre`. The prompt directs plain confirmations to the Lead. During an open turn the Lead is the sole target for structured input and the classifier chooses follow-up or steer. The journal still replays once. Compatibility remains T0 for 0.57.1.

- Targeted `wsagent` race checks passed 132 tests and 271 subtests. Five repetitions with `GOMAXPROCS=2` passed 85 tests and 330 subtests. A temporary overlay removing the release wake reproduced the direct-route report stall.
- `go vet ./internal/wsagent`, the four required static guards, the dashboard and inbox journal tests and the MCP marker and permission tests passed. No new baselines, skips or warnings in the integrated checks.
- Admission remains a point-in-time check. A sub-lead may wake later and post status independently. An active `explore_new` worker lacks a playbook marker and still blocks both sidecars under (9838). A marked `explore` child with an empty role can run alongside them. The classifier tests use scripted replies and validate prompt data and delivery. Prompt wording was checked against (9833).
- Full review of `03b4b67dc2..2fc674f3c0` produced clean read-only receipts for correctness, fit, tests and performance. No Critical or Important findings remained.
