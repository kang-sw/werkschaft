---
title: "티켓 승격 후 착수 시그널 및 화이트보드 상태·티켓 경고 규칙 복원"
related:
  261225-feat-ticket-promotion-staleness-and-close-dependent-notify: sibling split from ready-promotion-signal-and-wb-state (data/tool/waiting_on layer)
  261225-bug-whiteboard-topic-splitting-rules-and-executor-warning: edits overlapping whiteboard prompt and manifest files; coordinate merge serially
  261115-feat-ws-revive-topic-state-summaries: shares topic_state.go structuralWarnings StatusOpen ask-count basis
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 5c427ce5747642d5
sage-review-design-reviewed: 5c427ce5747642d5
completed: 2026-12-25
---

# Post-Promotion Disposition Signal, Restored Whiteboard State Rules, and Ticket-Aware Structural Warnings

## Background

During active parallel ticket operations, newly designed tickets tended to accumulate in `todo/` by default and tickets promoted to `ready/` could remain unstarted without explicit visibility to the user because three workflow layers drifted apart:

1. **Missing `ready/`-first promotion default and post-promotion disposition signal:** `agents-plugin-wsflow/rsrc/ticket-section.md:63` (`Next:`) neither proposes `ready/` promotion as the recommended default after drafting an actionable ticket nor requires the lead to report a concrete execution disposition to the user after promoting a ticket to `ready/`.
2. **Dropped whiteboard state rules in the sidecar split:** `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md:14-15` (inside `lead-only` blocks) already required keeping ticketed topics open through promotion, forbidding parking an unstarted `ready/` ticket in `waiting` without an open ask, and transitioning merged work to `awaiting-confirmation` with a final `check`. When the lead manual was split into `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` and `vanilla-whiteboard-execute.md`, these state/ticket rules were omitted (only the shorter "Keep waiting topics open. Close implementation work only after merge and an answered final `check`." clause survives at `whiteboard-execute.md:7`), while `whiteboard-executor.md:26` explicitly ignores `lead-only` blocks.
3. **Unrelayed and ticket-unaware server structural warnings:** Server `structuralWarnings()` (`agents-plugin-tool/internal/wswhiteboard/topic_state.go:509-550`, joined into `out.Info` at `store_apply.go:312`) only emits `discussing_without_open_items` and `waiting_without_implementing` and has no awareness of ticket status or active leases (`view.go:261-267`). Furthermore, `mcp/whiteboard_tools.go:360-361` delivers `outcome.Info` under an `info:` prefix, whereas `whiteboard-executor.md:64` only directs the executor to inspect `warning:` lines, so server structural warnings are never relayed back to the lead.

## Decisions

- **(7553) Mandatory post-promotion user disposition signal (no execution-slot / WIP-cap premise):** After promoting a ticket to `ready/`, the lead must explicitly classify and signal its execution disposition to the user using one of four statuses: immediate start, assigned to parallel batch N (or queued for execution), held on prerequisite or policy, or retained in backlog. Shipped workflow text must NOT introduce an invented "execution slot" or fixed WIP-cap concept.
  - *Rejected:* Adding a fixed execution-slot or WIP-cap gate that blocks `ready/` promotion; leaving post-promotion disposition reporting optional.
- **(7554) Three-layer whiteboard state & ticket hygiene guard:** Restore the dropped whiteboard state and `ready/` ticket-parking rules in the shipped lead manual fragments (`whiteboard-execute.md` and `vanilla-whiteboard-execute.md`, plus `whiteboard.md` lead-only text only if needed), add an executor post-check/relay rule in `whiteboard-executor.md` so state/ticket hygiene findings and server `info:` structural warnings reach the lead in `report`, and extend server `structuralWarnings()` with ticket/lease awareness to emit a response-only warning (never a hard write refusal or synthesized ask, preserving `261114-feat-ws-whiteboard-topic-state-and-lead-nudges` design rationale) when an unstarted/unleased `ready/` ticket is parked in `waiting` without an open ask.
  - *Rejected:* Restoring lead prompt text alone without executor/server feedback; making server structural checks hard blockers that reject whiteboard updates.
- **(7558) Split into two small T0 tickets:** Keep prompt/manual wording, executor post-check/relay, and server `structuralWarnings` ticket awareness in this ticket; isolate `promoted:` frontmatter dates, soft unstarted-ready advisories, `tickets.close` reverse-dependent notifications, and `.dropped/` blocker alignment in sibling `261225-feat-ticket-promotion-staleness-and-close-dependent-notify`.
  - *Rejected:* Combining all prompt, ticket-mutation, and `waiting_on` changes into a single large phased ticket.
- **(7559) Immediate Sage review and `ready/` promotion path:** Land this ticket and sibling `261225-feat-ticket-promotion-staleness-and-close-dependent-notify` with immediate Sage design+completeness review via `ticket-handler` to promote both directly into `ready/`, then present the mandatory post-promotion start/queue disposition signal to the user.
  - *Rejected:* Keeping both newly designed tickets parked in `todo/` backlog.
- **(7560) Strict T0 compatibility posture against `v0.56.2` baseline:** Keep this ticket strictly T0 against released tag `v0.56.2` by limiting changes to shipped prompt text, response-only `structuralWarnings` strings in `Outcome.Info`, and optional Go-side resolver plumbing without modifying MCP tool descriptions, schemas, `/mcp` hello, or on-disk store formats. Record the next sequential `**[Unreleased as of \`v0.56.2\`]**` row in `ai-docs/manuals/release-compatibility.md` during implementation.
- **(7561) Sibling coordination, executor relay placement, ask-count basis, and resolver boundary:** Link `261225-bug-whiteboard-topic-splitting-rules-and-executor-warning` via `related:` so dispatch is not serialized across unrelated work (shared prompt/manifest files rebase cleanly at merge); add the executor `info:` structural-warning relay and state/ticket post-check at `whiteboard-executor.md:64-67` (warning-inspection bullet and sub-bullets) and `:74` (`## Issues`), leaving the sibling-owned `:73` (`## Editorial Notes` routing/split line) untouched per `(7999)`; keep `structuralWarnings()` on its existing `StatusOpen` basis so `261115-feat-ws-revive-topic-state-summaries` stays unperturbed; supply ticket/lease awareness to `structuralWarnings()` through an optional resolver interface extension backed by MCP `TicketOwnership` (falling back in plain folders without an origin ticket index to checking whether a matching `implementing` topic exists).
  - *Rejected:* Adding a hard `blocked-by:` edge on the sibling; editing the sibling's `:45,:72` lines (`:45,:73` at current HEAD after line drift); unifying `StatusOpen` with `OpenAskCount`; reading the ticket filesystem directly inside `wswhiteboard` (`view.go:261-264`).
- **(7563) Codify two-step `ready/`-first promotion default + post-promotion start/queue signal in shipped `ticket-section.md`:** Update `agents-plugin-wsflow/rsrc/ticket-section.md` so drafting a new actionable ticket proposes `ready/` promotion as the recommended default via a policy ask (parking in `todo/` backlog only when the user explicitly opts for backlog), retiring the `todo/`-by-default JIT premise, and immediately follows promotion with the mandatory post-promotion start/queue disposition signal (including queueing into a parallel batch).
  - *Rejected:* Limiting `ticket-section.md` to the post-promotion signal alone while leaving the `ready/`-first promotion default as a local session preference.
- **(7999) Executor prompt edit anchors re-grounded after line drift (auto-confirmed technical, grounding gap):** Confine executor prompt edits to `whiteboard-executor.md:64-67` and the `## Issues` line `:74` over editing `:73` - at HEAD `:73` is the `## Editorial Notes` routing/split line that the sibling cites as `:72` (one line was inserted by the held-only-intent commit `0f6e456e05`), so `(7561)`'s original `:73-74` anchor would collide with the sibling-owned line it rejects editing.
- **(8002) `waiting_ready_unstarted` trigger source and cadence (auto-confirmed technical, design-review autonomous):** A `waiting` topic "references" a `ready/` ticket through its `waiting_on` targets (the `on=` list normalized by `normalizeWaitingOn`, `topic_state.go:382`), over any other topic-ticket link - this is exactly the whiteboard.md:14 rule ("never park an unstarted `ready/` ticket in `waiting` without an open ask"). The warning fires when any target resolves to a `ready/` ticket with no active lease and the topic has no `StatusOpen` ask; a topic held on such a prerequisite clears it by opening an ask that states the disposition. It is recomputed with the same per-apply cadence and topic scope as the existing two structural warnings (no dedupe state), keeping it response-only.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/skill-authoring.md`
- Convention: `ai-docs/manuals/wsflow-mirroring.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- **Shipped prompt hard pins:**
  - `agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` MUST preserve **exact 12 bullets** (`whiteboard_sidecar_prompt_test.go:174`), keep the 342-byte `ws:wref` line byte-identical, and avoid all banned substrings including `wb:` and `whiteboard.update` (`checkSidecarText`, `whiteboard_sidecar_prompt_test.go:18-48`). Express state rules in plain prose (for example, "state `waiting` on a ticket"), never literal `wb:state`.
  - `agents-plugin-wsflow/rsrc/lead-workflow-manual/vanilla-whiteboard-execute.md` (currently 1579 B) feeds the vanilla workflow manual prose, which MUST stay `<= 16000 B` and strictly smaller than the wsflow prose (`TestVanillaWorkflowModeManualAndContext`, `workflow_mode_manual_test.go:230,518-522`).
  - Executor `playbook.read("whiteboard")` MUST stay `<= 9600 B` (`whiteboardReadHostCapBytes`, `mcp/whiteboard_views_read_test.go:15,55-62`); any edit to `agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` must stay inside existing `lead-only` blocks (`:11-20`, `:122-124`; another block opens at `:126`) so executor-visible bytes do not grow. Note that `boardSidecarPromptResourcePaths` (`whiteboard_prompt_digest.go:18`) hashes `whiteboard-executor.md` and `whiteboard.md`, so live executors respawn when either changes.
- **Shipped-surface neutrality:** All shipped prompt prose MUST be downstream-first and host-neutral in English (no repository-specific names, paths, local host rules, or hardcoded execution-slot/WIP-cap concepts).
- **Manifest and golden regeneration:** Updating `rsrc/ticket-section.md`, `rsrc/run-section.md` (if touched), `rsrc/lead-workflow-manual/*whiteboard-execute.md`, `rsrc/whiteboard-executor/whiteboard-executor.md`, or `rsrc/whiteboard/whiteboard.md` requires regenerating `agents-plugin-wsflow/rsrc/manifest.json` and `agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-workflow-manual.golden` (`WS_REGEN_HARNESS_WORDING_GOLDEN=1`, `playbook_harness_golden_test.go:20,75`).
- **Do not duplicate sibling edits:** Leave `261225-bug-whiteboard-topic-splitting-rules-and-executor-warning`'s topic-splitting clauses (sibling-cited `whiteboard-execute.md:5,:7,:11` = routing/subject bullets `:6-7` and comment bullet `:11` at HEAD, `whiteboard.md:12`, sibling-cited `whiteboard-executor.md:45,:72` = `:45,:73` at HEAD) owned by that ticket.
- **Return-shape and tool-doc stability:** Do NOT alter MCP tool descriptions, schemas, or return types (`TestDocReturnShapePreservesExistingSurfaces`, `testdata/return-shapes/baseline.json`).
- **Bounded performance (`performance.md`):** Ticket/lease lookups feeding `structuralWarnings()` MUST be bounded and fail-open without full-board body reads or `git log` scans under board locks (matching `wswhiteboard/board_notice.go:562` and `memoTicketResolver` prefetch-outside-lock discipline in `mcp/whiteboard_nudges.go:313-322`).
- **Out of scope:** `promoted:` frontmatter dates, `tickets.move`/`tickets.query` unstarted-ready advisories, `tickets.close` reverse-dependent notifications, and `.dropped/` blocker alignment belong in `261225-feat-ticket-promotion-staleness-and-close-dependent-notify`.

## Prior Decisions

- 1a94b48beb (2026-11-15, commit): "T0: additive result text, old binaries unaffected; no stored data, schema or argument change." — bearing: supports
- 261115-feat-ws-whiteboard-researching-state (2026-11-15, Decisions): "The `discussing_without_open_items` warning does not apply to researching. Keep the general stale-topic nudge state-independent; do not exempt research, change thresholds, or reinterpret open-item" — bearing: constrains
- 7db0bd8c53 (2026-11-29, commit): "Keep blocked/queued/waiting topics open in <wb:state value="waiting" on="..."/> rather than prematurely closing them on ticket deferral or prerequisite wait." — bearing: supports
- 079dd5ba5d (2026-12-20, commit): "whiteboard.md marks lead-only orchestration with 10 balanced standalone <!-- lead-only --> / <!-- /lead-only --> pairs; shared grammar, complete examples, and authoring guards stay outside blocks" — bearing: constrains
- 0f6e456e05 (2026-12-25, commit): "Manifest regenerated via generate-package-assets.py --regen-manifest; --check ok. New sentence pinned in TestWhiteboardSidecarExecutorPromptContract." — bearing: constrains
- 4f2ebe1dec (2026-12-25, commit): "whiteboard-views resolves in readPlaybook before the rsrc loader (like retired-stem early returns), so it is not an rsrc stem and never shows up in playbook.render discovery." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | rsrc/ticket-section.md, rsrc/lead-workflow-manual/whiteboard-execute.md and vanilla-whiteboard-execute.md, rsrc/whiteboard-executor/whiteboard-executor.md, wswhiteboard/topic_state.go, store_apply.go, view.go, mcp whiteboard_nudges.go, manifest.json, harness goldens, release-compatibility.md |
| scope.surface | cross-module | shipped wsflow prompts plus wswhiteboard structuralWarnings and mcp ownership plumbing |
| scope.new_public_symbol | yes | optional exported resolver interface extension of wswhiteboard.TicketResolver (view.go:265) |
| scope.new_type_contract | yes | optional lease-aware resolver interface and new waiting_ready_unstarted Outcome.Info string |
| scope.test_surface | existing | wswhiteboard/topic_state_test.go:105,343,352; nudge_test.go:27,104; mcp/whiteboard_topic_state_test.go:66; whiteboard_tools_test.go:631; whiteboard_sidecar_prompt_test.go; workflow_mode_manual_test.go; playbook_harness_golden_test.go; whiteboard_views_read_test.go; doc_return_shape_test.go |
| complexity.reuse_points | confirmed | TicketResolver view.go:265; memoTicketResolver mcp/whiteboard_nudges.go:313-322; ownershipView.ownership mcp/ticket_index_view.go:124; joinInfo store_apply.go:312 |
| complexity.side_effect_risk | moderate | whiteboard-executor.md and whiteboard.md are hashed by boardSidecarPromptResourcePaths (mcp/whiteboard_prompt_digest.go:18) so live executors respawn; resolver plumbing touches the apply path at store_apply.go:312 |
| risk.correctness | moderate | new warning must not false-trigger for leased tickets, open asks, or plain folders without an origin ticket index |
| risk.fit | moderate | shared prompt and manifest files with ready sibling 261225-bug-whiteboard-topic-splitting-rules-and-executor-warning; structuralWarnings is a no-arg State method needing resolver plumbing |
| risk.test | moderate | hard prompt pins: 12 bullets, 342 B wref line, banned substrings, 9600 B executor read cap, vanilla 16000 B bound, harness goldens and manifest regen |
| risk.security_or_contract | moderate | shipped downstream prompt text and new Outcome.Info string under T0 against v0.56.2; tool descriptions and return shapes must stay unchanged |

## Phases

### Phase 1: Two-Step Promotion Signal, Restored Whiteboard State Rules, and Ticket-Aware Structural Warnings

Implement the three-layer promotion-signal and whiteboard state/ticket hygiene guard:

1. **Lead two-step `ready/`-first promotion default & post-promotion signal (`agents-plugin-wsflow/rsrc/ticket-section.md`, and `run-section.md` if alignment is needed):**
   - Update `ticket-section.md` (around `:63`, `Next:`, and drafting/promotion flow guidance) to codify the two-step workflow per `(7553)` and `(7563)`: (a) after drafting an actionable ticket, propose `ready/` promotion as the recommended default via a policy ask (parking in `todo/` backlog only when the user explicitly opts for backlog), retiring any `todo/`-by-default JIT premise; and (b) immediately after promoting a ticket to `ready/`, require the lead to present a mandatory post-promotion start/queue disposition signal to the user using one of the four confirmed statuses (immediate start, assigned to parallel batch N / execution queue, held on prerequisite/policy, or retained in backlog) without introducing any execution-slot or fixed WIP-cap premise.
   - Add a brief reference at `ticket-section.md:59` reminding leads to review any reverse-dependent notifications surfaced on `tickets.close` (done/dropped).
2. **Restored whiteboard state & `ready/` ticket-parking rules (`agents-plugin-wsflow/rsrc/lead-workflow-manual/whiteboard-execute.md` and `vanilla-whiteboard-execute.md`):**
   - Fold the dropped rules from `whiteboard.md:14-15` into existing bullets (`:7` and `:13` in `whiteboard-execute.md`; `:7` already carries "Keep waiting topics open. Close implementation work only after merge and an answered final `check`.", so add only the missing clauses; keeping exact 12 bullets, byte-identical 342-byte `ws:wref` line, and zero banned substrings): keep ticketed topics open through discussion, ticketing, and `ready/` promotion; never park an unstarted `ready/` ticket in `waiting` without an open ask; transition merged implementation work to `awaiting-confirmation` with a final `check` summary and close only after the user's answer.
   - Mirror the concise rule in `vanilla-whiteboard-execute.md` within its `16000 B` and smaller-than-wsflow bounds.
3. **Executor `info:` structural-warning relay & post-check (`agents-plugin-wsflow/rsrc/whiteboard-executor/whiteboard-executor.md`):**
   - Update `whiteboard-executor.md:64-67` and the `## Issues` line `:74` (per `(7561)`/`(7999)`, leaving the sibling-owned `## Editorial Notes` line `:73` untouched) so the executor inspects `info:` lines returned by `whiteboard.update` (`mcp/whiteboard_tools.go:360-361`) alongside `warning:` lines, relays server structural warnings verbatim into `report` (`## Issues` or `## Editorial Notes`), and flags mismatches where a topic tied to an unstarted `ready/` ticket is set to `waiting` without an open ask.
4. **Server `structuralWarnings()` ticket & lease awareness (`agents-plugin-tool/internal/wswhiteboard/`, `internal/mcp/`):**
   - Extend `structuralWarnings()` (`wswhiteboard/topic_state.go:509-550`, currently a no-argument `(*State)` method invoked at `store_apply.go:312` with no resolver in scope, so the resolver must be plumbed into the apply path) via an optional resolver interface extension of the status-only `wswhiteboard.TicketResolver` (`view.go:261-267`) backed by MCP `TicketOwnership` (per `(7561)`), keeping `wswhiteboard` free of direct filesystem reads.
   - Emit a new response-only structural warning string in `Outcome.Info` (e.g., `waiting_ready_unstarted: ...`) when a topic in state `waiting` references (via its `waiting_on` targets per `(8002)`) a `ready/` ticket that is not actively leased/running and has no open ask (preserving `StatusOpen` ask-count basis per `(7561)`).
   - Ensure leased/active `ready/` tickets (via `TicketOwnership` in `wsdoc/tickets.go:165-200`, resolved by `ownershipView.ownership` at `mcp/ticket_index_view.go:124` from `loadOwnershipView` `:35` as in `server_dispatch_tickets_playbook.go:86`, and supplied through the `memoTicketResolver` prefetch in `mcp/whiteboard_nudges.go:313-322`; `mcp/whiteboard_panels.go` does not consume `TicketOwnership` today) and topics with an open ask or an active `implementing` topic in plain-folder fallback do NOT false-trigger.
   - Preserve response-only semantics: never reject writes or synthesize asks.
5. **Artifacts, compatibility record, and verification:**
   - Regenerate `agents-plugin-wsflow/rsrc/manifest.json` and `agents-plugin-tool/internal/mcp/testdata/harness-wording/{claude,codex,pi}-workflow-manual.golden`.
   - Add the next sequential T0 `**[Unreleased as of \`v0.56.2\`]**` scenario row to `ai-docs/manuals/release-compatibility.md` (per `(7560)`; latest row at HEAD is `92` at `:243`, so next is `93` unless another branch lands first).
   - Verification:
     - Prompt/golden/manifest guards pass (`TestWhiteboardSidecar*` incl. `TestWhiteboardSidecarLeadPrompts` and `TestWhiteboardSidecarExecutorPromptContract`, `TestVanillaWorkflowModeManualAndContext` and the other `workflow_mode_manual_test.go` tests, `TestHarnessWordingGolden`, the 9600 B read-cap tests in `whiteboard_views_read_test.go`, the prompt-digest tests in `whiteboard_prompt_digest_test.go`, `TestDocReturnShapePreservesExistingSurfaces`).
     - Unit & MCP tests cover: (a) `waiting` topic on unleased `ready/` ticket with no open ask emits the new `structuralWarnings` string in `Outcome.Info` and `mcp/whiteboard_tools.go` outputs it under `info:`; (b) `waiting` topic on leased `ready/` ticket does not warn; (c) `waiting` topic with open ask does not warn; (d) plain-folder fallback without origin ticket index behaves cleanly without false warnings or I/O errors; (e) existing `discussing_without_open_items` and `waiting_without_implementing` tests remain green.
     - Run targeted `go test -race` across `./internal/wswhiteboard/...`, `./internal/mcp/...` (prompt/whiteboard/return-shape suites), and `./internal/wsdoc/...`.

### Result (3b0acb7936) - 2026-12-25

Landed on `impl/develop/silk-penny-genre` (`6b1c9111aa..3b0acb7936`; develop `78cf9b7446` merged at `17b0552ed2`).

- **Lead promotion signal (`ticket-section.md`):** the `Next:` line proposes `ready/` promotion as the default through a policy ask (`todo/` only on an explicit backlog choice). After promotion the lead must report one of four dispositions: start now; queued into a named parallel batch or execution queue; held on a named prerequisite or policy; retained in backlog. `Start Run` is scoped to tickets dispositioned to start now. After `tickets.close`, the lead reviews and relays any reverse-dependent notices it reports. No execution-slot or WIP-cap wording.
- **Whiteboard state rules restored:** `whiteboard-execute.md` bullet 7 (appended after the sibling's text) and `vanilla-whiteboard-execute.md` restore three rules: keep ticketed topics open through `ready/` promotion; never park an unstarted `ready/` ticket in `waiting` without an open ask; move merged work to `awaiting-confirmation` with a final `check`. Still 12 bullets; the 342 B wref line is untouched; pinned by `TestWhiteboardStateTicketHygieneRules`.
- **Executor relay:** `whiteboard-executor.md:64-67` inspects `info:` lines and relays the structural warnings verbatim under `## Issues`. It also flags state/ticket mismatches. The sibling's `## Editorial Notes` line is kept verbatim. The sidecar `whiteboard.update` success response previously never printed `outcome.Info`. It now emits one `info:` line per structural warning, never the lead's stale or transition nudges.
- **Server warning `waiting_ready_unstarted: "<topic>" (ticket:<stem>)`:** fires for a non-closed `waiting` topic with no `StatusOpen` item whose `ticket:` waiting target is in `ready/` and not started.
  - Under the board lock, Apply only collects `Outcome.WaitingReady` candidates, using the stat-based `Env.Tickets` status resolver.
  - After all locks are released, the MCP handler loads the cache-only ownership view at most once per committed update that has candidates.
  - A ticket counts as started when it has a self/local/remote lease or is closed on origin. When the index is absent, unknown or partial, it counts as started only if an open `implementing` topic links it.
  - The warning is then formatted with `wswhiteboard.WaitingReadyUnstartedWarning`.
  - Response-only: no refusals and no synthesized asks. The `Info` text of the two existing warnings is byte-identical.
- **Artifacts:** `rsrc/manifest.json` and the three harness goldens were regenerated. The `wsrsrc` legacy-manual pin moved by +560 B, which equals the `ticket-section.md` delta.
- **Compatibility:** release-compatibility Row 94, T0 `(7560)`. Pointer 95; Row 93 is reserved by an unmerged branch, and whichever lands second renumbers.

Verification (on `d9f12cf185`; `3b0acb7936` is docs-only):
- `go build ./...` and `go vet` (wswhiteboard, mcp): ok, 0 warnings. gofmt is clean on touched files.
- `generate-package-assets.py --check`: ok. `go test ./internal/wsrsrc/...`: ok.
- wswhiteboard anchored structural, topic-state, waiting and nudge suites: ok. The full package passed pre-merge.
- internal/mcp anchored `TestWhiteboard.*|TestBoardSidecar.*|TestHarnessWordingGolden|TestDocReturnShapePreservesExistingSurfaces|TestVanilla.*|TestWorkflowMode.*`: ok (243 s).
- Targeted `-race` on the new resolver and handler tests: ok.
- `wsdoc` is untouched, so it was not run.

Review: full, four `:large` lenses over `6b1c9111aa..f21d1049db`.
- Round 1: correctness, fit and test clean (Minor only); performance had one Important (lock-held lease load).
- Repair: `45d5b6bfcb` and `d9f12cf185`.
- Round 2: fresh correctness and performance reviewers, clean over `6b1c9111aa..3b0acb7936`.

Performance rationale: the remaining ~15-20 cache-only git spawns (~200-300 ms) run only on updates with candidates, and only after every lock is released, so they delay only the caller's own response. Fetch-free and log-free.

Decisions:
- Lease awareness happens in the host after the lock, not inside Apply, to meet the Bounded performance constraint. `TicketLeaseResolver` remains the exported lease contract.
- The sidecar relays structural warnings as `info:` lines, because the executor path never received `Info`, which the ticket background had assumed.
- The lighter lease-only loader is not done (Minor).
