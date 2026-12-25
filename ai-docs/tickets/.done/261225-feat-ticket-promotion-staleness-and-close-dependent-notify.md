---
title: "티켓 승격일 기록·미착수 적체 소프트 경고 및 종료 시 선행 의존 알림"
related:
  261225-feat-ready-promotion-signal-and-wb-state-rules: sibling split from ready-promotion-signal-and-wb-state (prompt/WB-state/structuralWarnings layer)
  261210-feat-deterministic-tickets-select-and-route-facts-schema: keep dispatch_blocked and tickets.select boundaries non-overlapping
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 75003f9c2185b73a
sage-review-completeness-reviewed: 75003f9c2185b73a
completed: 2026-12-25
---

# Ticket Promotion Timestamp, Unstarted Ready Soft Advisories, Close-Time Dependent Notifications, and Dropped-Blocker Alignment

## Background

Four data- and tool-layer gaps allow promoted `ready/` tickets to age invisibly and leave dependent tickets and waiting whiteboard topics out of sync when prerequisites close:

1. **No promotion timestamp on `ready/` tickets:** Stem prefixes record creation date only (`mcp/whiteboard_panels.go:112-115`), Sage stamps carry content hashes without dates (`wsdoc/tickets_sage.go:604-609`), and `TicketMoveOptions.Today` (`wsdoc/tickets_mutate.go:37`, commented "kept for symmetry; unused") is never read by `TicketsMove` and never set by the move handler (`mcp/server_dispatch_tickets_playbook.go:375-381`).
2. **No soft backlog or staleness advisories:** Neither `tickets.move` (when moving to `ready/`) nor `tickets.query` warns when unleased `ready/` tickets accumulate or sit unstarted for days.
3. **No close-time reverse-dependent notification:** `TicketsClose` (`wsdoc/tickets_mutate.go:100-198`, handled in `mcp/server_dispatch_tickets_playbook.go:195-239`) does not report open tickets (`ready/`, `todo/`, `idea/`) whose `blocked-by:` lists the closed stem, leaving stale `blocked-by:` references after `.done/` closes and stranded dependents after `.dropped/` closes.
4. **Semantic and UX mismatch on `.dropped/` prerequisites:** `wsdoc/tickets_deps.go:143-161` (`edgeLanded`) treats a whole-ticket edge as landed only when the prerequisite is `.done/` and blocks dispatch on `.dropped/` with the generic terse text shared by every non-`.done` status (`blocked-by prerequisite X is in .dropped/, not .done/`, `:150-151`); phase-scoped edges land on the phase's `### Result` regardless of directory (`:153-160`). Meanwhile `wswhiteboard/waiting_on.go:177-180,314` treats both `done` and `dropped` as `Resolved=true`, causing `assets/page.tmpl:23` (`topicdeps`) to render the waiting topic button as green "all resolved" and `planUnblocked` (`waiting_on.go:339`) to announce `"ready to proceed; resolved targets: ..."` without indicating a blocker was dropped. Per-row dependency rendering already marks a dropped target (`x` dot plus the existing `wb.waiting.dropped` label); only a topic-level marker and nudge wording are missing.

## Decisions

- **(7553) / (7557) Record `promoted: YYYY-MM-DD` on `ready/` landing and emit soft unstarted-ready advisories (`>=5` unleased or `>=3d` unstarted):** When `tickets.move` lands a ticket in `ready/`, write `promoted: YYYY-MM-DD` into its frontmatter via existing `writeFrontmatterField` (`tickets_mutate_sage_io.go:386-420`) and `TicketMoveOptions.Today` (wired from `server_dispatch_tickets_playbook.go:375-381`, inside the `settlesReview` rollback window before `moveTicket`). Emit soft, non-blocking advisories (never hard caps, never promotion refusals, and never an invented "execution slot" concept) when unleased `ready/` tickets reach `>= 5` or remain unstarted for `>= 3` days.
  - *Rejected:* Hard WIP/slot caps refusing promotion; count-only one-liner without promotion date or staleness detection.
- **(7555) Close-time reverse-dependent notifications on `tickets.close` (`done` and `dropped`):** After `tickets.close` closes a ticket to `.done/` or `.dropped/`, scan open ticket directories (`ready/`, `todo/`, `idea/`) for `blocked-by:` edges referencing the closed stem (post-`unlock()`, bounded, fail-open) and surface affected dependent stems and statuses in the `tickets.close` plain-text response, including actionable next-step guidance when closing to `dropped` and noting newly unblocked dependents when closing to `done`.
  - *Rejected:* Full-board `boardByStem` scan reading `.done/`/`.dropped/` bodies on every close; leaving `tickets.close` blind to reverse dependents.
- **(7556) Keep `.dropped/` dispatch gate safely blocked + clearer reason text + whiteboard "blocker dropped" topic marker:** Keep `wsdoc/tickets_deps.go:143-161` (`edgeLanded`) blocking dispatch when a `blocked-by:` prerequisite is in `.dropped/` so workers are never dispatched against missing producer code. Clarify the `.dropped/` `dispatch_blocked` reason text to tell the lead to repoint/remove the `blocked-by:` edge or drop/re-scope the dependent ticket. On the whiteboard side (`wswhiteboard/waiting_on.go`), keep `Resolved=true` so the waiting topic still wakes the lead, while adding a distinct topic-level "blocker dropped" marker and unblocked-nudge wording so a dropped prerequisite is clearly distinguished from a completed `done` blocker.
  - *Rejected:* Auto-unblocking `dispatch_blocked` when a prerequisite moves to `.dropped/`.
- **(7558) Split into two small T0 tickets:** Keep `promoted:` frontmatter dates, soft unstarted-ready advisories, `tickets.close` reverse-dependent notifications, and `.dropped/` blocker alignment in this ticket, separated from prompt/whiteboard-state/structuralWarnings changes in sibling `261225-feat-ready-promotion-signal-and-wb-state-rules`.
  - *Rejected:* Combining all axes into one large phased ticket.
- **(7559) Immediate Sage review and `ready/` promotion path:** Land this ticket and sibling `261225-feat-ready-promotion-signal-and-wb-state-rules` with immediate Sage design+completeness review via `ticket-handler` to promote both directly into `ready/`, then present the mandatory post-promotion start/queue disposition signal to the user.
  - *Rejected:* Keeping both newly designed tickets parked in `todo/` backlog.
- **(7560) Strict T0 compatibility posture against `v0.56.2` baseline:** Keep this ticket strictly T0 against released tag `v0.56.2`: `promoted: YYYY-MM-DD` frontmatter is ignored on read (`wsdoc/frontmatter.go:19-81`, `tickets_verify.go:158-196`), preserved verbatim on `v0.56.2` writes (`tickets_mutate_sage_io.go:386-420`, no key-prefix collision), and excluded from Sage body digests (`tickets_sage_freshness.go:286-297`); `tickets.move` and `tickets.close` retain plain `"string"` return shapes (`testdata/return-shapes/baseline.json:512,515`) and `TicketMutateResult` is unmarshalled Go-only (`tickets_mutate.go:42`); no tool descriptions or schemas change. Record the next sequential `**[Unreleased as of \`v0.56.2\`]**` row in `ai-docs/manuals/release-compatibility.md` during implementation.
- **(7562) Soft-advisory surface, legacy undated fallback, and dropped-blocker marker boundary:** Emit `>=5` unleased / `>=3d` unstarted soft advisories as fail-open plain-text lines on `tickets.move` (when landing in `ready/`, via `tip:`) and `tickets.query` text mode only (within the `7680 B` discovery text budget, exposing only an optional per-ticket `promoted` JSON field while preserving `tickets.query`'s bare JSON array/object shape); for legacy `ready/` tickets lacking `promoted:`, fall back to the stem creation date explicitly labeled `created:` (never conflated with `promoted:`); implement the waiting-topic "blocker dropped" marker in Go (`waiting_on.go`, `view_build.go`, `render_assets.go`), `assets/page.tmpl:23`, and all 11 `wsi18n/tables/*.json` locales while reusing existing CSS classes (zero JS/CSS changes).
  - *Rejected:* Wrapping `tickets.query`'s JSON bare array in a meta object (would break T0/callers); silently omitting legacy undated `ready/` tickets from staleness checks; introducing new frontend CSS/JS components for the dropped-blocker marker.
- **(8000) "Unleased" predicate for soft advisories (auto-confirmed technical, grounding gap):** Count a `ready/` ticket as unleased when `ownershipView.ownership(stem, status)` (`mcp/ticket_index_view.go:124`) reports no active lease, over reusing `availableToCaller` (`:162`) - `availableToCaller` treats the caller's own leases as available, which would count the caller's started work as unstarted. When the ownership view is nil or absent (plain folders without an origin ticket index), every `ready/` ticket counts as unleased because no lease record can exist there.
- **(8001) `.dropped/` reason refinement scope (auto-confirmed technical, grounding gap):** Refine only the whole-ticket branch (`edge.Phase == 0`, `tickets_deps.go:150-151`) by splitting out a `.dropped` case, and leave phase-scoped edges (`:153-160`, landed on the phase's `### Result` in any directory) unchanged - a phase with a recorded Result means its producer code already landed, so the `(7556)` missing-producer premise does not apply there, and other non-`.done` statuses keep the existing generic text.
- **(8003) Held `ready/` tickets stay in the advisory counts (auto-confirmed technical, design-review autonomous):** Count every unleased `ready/` ticket, including ones whose `blocked-by:` is unlanded, over excluding them - `dispatch_blocked` is deliberately computed only on the single-stem point-resolve (`server_dispatch_tickets_playbook.go:63-73`) because it needs the whole-board `boardByStem` scan, which the bounded-performance constraint forbids on listing/move paths, and a frontmatter-only exclusion would also hide stale edges after `.done` closes. The advisory stays soft and silent below thresholds; held dispositions are communicated by the sibling's post-promotion signal.
- **(8004) `promoted:` on re-promotion and downward moves (auto-confirmed technical, design-review autonomous):** Every `ready/` landing overwrites `promoted:` with the current date (`writeFrontmatterField` replaces an existing key), so a re-promoted ticket never looks old. A downward move out of `ready/` leaves the field untouched, over clearing it - downward moves never enter the rollback-protected settle window, and advisories scan only `ready/`, so a stale value on a `todo/`/`idea/` ticket is inert until the next promotion overwrites it.
- **(impl 2026-12-25) Implementation-time technical decisions (worker, auto-confirmed):** (a) Compatibility re-graded **T0 vs `v0.56.2`** at landing; recorded as `release-compatibility.md` Row 94, skipping Row 93 because unmerged `impl/develop/smock-twirl-ecard` reserves it, so expect a pointer/number conflict at merge. (b) `promoted` is NOT added to the `tickets.query` `fields` projection allowlist. It appears only on unprojected JSON rows. The ws/doc detail must list every allowlisted field, and that text is hash-pinned by `testdata/return-shapes/baseline.json`, which this ticket forbids changing. `ticketQueryJSONOnlyFields` keeps the allowlist drift guard honest. (c) The (8000) unleased predicate is `OwnershipUnowned && !OriginClosed`; `OwnershipUnknown` stays quiet. (d) The `tickets.query` text advisory applies the listing's `assigned_to_me` omit filter and `unleased_or_mine` exclusion, so it never names a stem the listing omitted. Text `query`/`mentions_ticket_stem` filters stay board-level per (8003). (e) `tickets.move` reuses the ownership view `guardMoveClose` already loaded and never reloads it. (f) The whiteboard dropped-blocker marker uses the existing `amber` class and `ask` sprite icon.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md`
- Convention: `ai-docs/manuals/release-compatibility.md`
- Convention: `ai-docs/manuals/performance.md`
- Convention: `ai-docs/manuals/testing.md`
- Convention: `ai-docs/manuals/dashboard-style.md`
- Convention: `ai-docs/manuals/frontend-authoring.md`
- Convention: `ai-docs/manuals/live-ui-workflow.md`
- **Verified `v0.56.2` frontmatter invariants:** `wsdoc/frontmatter.go`, `tickets_verify.go`, `tickets_mutate_sage_io.go`, and `tickets_sage_freshness.go` are identical between `v0.56.2` (`c2be2aeadc`) and `HEAD` (empty `git diff --stat`). Writing `promoted: YYYY-MM-DD` must stay inside `TicketsMove`'s `settlesReview` window (`tickets_mutate.go:281`, settle block `:288-325`) before `moveTicket` (`:327`) so `rollbackTicketWrites` (`tickets_mutate_sage_io.go:532`, called at `tickets_mutate.go:338`) undoes it on move failure; under an active sparse-checkout scope a changed file instead surfaces `PartialMutationNotice` (`tickets_mutate.go:335-337`, `captureTicketBytes` returns nil without a scope per `tickets_mutate_sage_io.go:556-559`), matching existing Sage-posture writes. Every `to == "ready"` move from `idea/`/`todo/` is upward, so the window always applies.
- **Return-shape and exact-output safety:**
  - Do NOT alter MCP tool descriptions, argument schemas, or `tickets.query` JSON bare-array/single-object shape (`TestDocReturnShapePreservesExistingSurfaces`; `testdata/return-shapes/baseline.json` description hashes `:146,149,150` and `:329,332,333` and return types `:512,515,516` for `tickets.close`/`tickets.move`/`tickets.query`).
  - Emit ZERO extra advisory or dependent-notification lines when thresholds are not met and no open reverse dependents exist, so unaffected callers and existing exact-string tests see unchanged output.
- **Status normalization:** Account for dotted (`TicketInfo.Status`: `.done`, `.dropped`) versus undotted (`TicketStatus` / `TicketResolver`: `done`, `dropped`) status representations across `wsdoc` and `wswhiteboard`.
- **Bounded performance (`performance.md`):**
  - Never use `git log`, `git blame`, or file `mtime` (`mcp/whiteboard_panels.go:112-115`) for promotion age.
  - Scan only open ticket directories (`ready/`, `todo/`, `idea/`) for `tickets.close` reverse dependents — never call `boardByStem` (`tickets_deps.go:170-188`) on close — and run the scan after the explicit `unlock()` (`server_dispatch_tickets_playbook.go:220`), failing open on error.
  - Soft backlog/staleness checks on `tickets.move` (to `ready`) must stay bounded to `ready/` + ownership view and fail open; `tickets.query` text advisories must respect `ticketDiscoveryTextBudget = 7680` (`server_tickets.go:514-518`).
- **11-locale i18n parity:** Any new `wb.waiting.*` key added for the dropped-blocker marker MUST be populated across all 11 locale tables in `agents-plugin-tool/internal/wsi18n/tables/*.json` (de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant) and verified by i18n parity tests (`wsi18n/keys_test.go`); the existing `wb.waiting.dropped` key (`en.json:8311-8321` block) may be reused. Also check `wswhiteboard/testdata/board-json-legacy/page.tmpl` (embedded by `board_json_test.go:22`, mirrors `topicdeps` at its `:22`) if template fixtures assert rendered markup.
- **Unified test wait criteria (`testing.md`):** New or modified tests must follow `wstestutil` wait criteria and Windows/CI static guards.
- **Out of scope:** Lead prompt/manual post-promotion disposition wording, restored `<wb:state>` lead rules, executor `info:` warning relay, and `structuralWarnings` ticket awareness belong in `261225-feat-ready-promotion-signal-and-wb-state-rules`.

## Prior Decisions

- e0175e08a7 (2026-09-13, commit): "The advisory covers exactly the in-between blockedByPromotionError deliberately allows (prerequisite in ready/, not landed); the closure already refused the idea/todo cases and the dispatch gate owns" — bearing: supports
- 260913-bug-ticket-selector-chooses-recorded-blocker (2026-09-13, Decisions): "Keep `blocked-by:` and the derived `dispatch_blocked` value as the only typed hard prerequisite gate." — bearing: supports
- 3fadb5362e (2026-11-15, commit): "T0: persist waiting_on and unblocked_receipt only as optional raw Entry members." — bearing: constrains
- 3fadb5362e (2026-11-15, commit): "Use one WaitingTopics resolver for rendering and daemon reconciliation. Topic closure/reopening, worktree-local done/dropped tickets and open policy/check asks supply evidence" — bearing: constrains
- 7db0bd8c53 (2026-11-29, commit): "Keep blocked/queued/waiting topics open in <wb:state value="waiting" on="..."/> rather than prematurely closing them on ticket deferral or prerequisite wait." — bearing: supports
- b02f0642fa (2026-12-24, commit): "Removed unused "bytes" import in internal/wsdoc/tickets_mutate.go after moving sage review/IO helpers to tickets_mutate_sage_io.go." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsdoc tickets.go, tickets_mutate.go, tickets_deps.go; mcp server_dispatch_tickets_playbook.go, server_tickets.go, ticket_index_view.go; wswhiteboard waiting_on.go, view_build.go, render_assets.go, assets/page.tmpl; wsi18n/tables/*.json; release-compatibility.md |
| scope.surface | cross-module | wsdoc ticket mutation plus mcp tickets.move/query/close text output plus wswhiteboard waiting view |
| scope.new_public_symbol | yes | TicketInfo promoted field and dropped-blocker marker field on WaitingView |
| scope.new_type_contract | yes | persisted promoted frontmatter key and optional promoted field in tickets.query JSON rows |
| scope.test_surface | existing | wsdoc/tickets_mutate_test.go, tickets_deps_test.go, tickets_sage_test.go; mcp/tickets_close_review_test.go, ticket_dispatch_gate_test.go, tickets_query_projection_test.go, ticket_index_view_test.go, doc_return_shape_test.go; wswhiteboard/waiting_on_test.go, deps_render_test.go, board_json_test.go; wsi18n/keys_test.go |
| complexity.reuse_points | confirmed | writeFrontmatterField tickets_mutate_sage_io.go:386-420; appendTip and blockedByPromotionWarning tickets_mutate.go:366; ticketScopeAnnotation server_tickets.go:480; ownershipView.ownership ticket_index_view.go:124; blockedByEntries tickets_verify.go:159-160; wb.waiting.dropped key |
| complexity.side_effect_risk | moderate | every ready landing now writes a frontmatter key inside the rollback window; close and move outputs gain conditional lines that exact-string tests may observe |
| risk.correctness | moderate | staleness thresholds, legacy created fallback, unleased predicate, and reverse-dependent scan must stay silent below thresholds and fail open |
| risk.fit | moderate | spans wsdoc, mcp, wswhiteboard template, and 11 locale tables; dotted vs undotted status representations |
| risk.test | moderate | exact-output tests on tickets.move/close/query, return-shape baseline, i18n parity, legacy board-json template fixture |
| risk.security_or_contract | moderate | new persisted promoted frontmatter key and additive tickets.query JSON field under T0 against v0.56.2 |

## Phases

### Phase 1: Promotion Date, Unstarted Ready Soft Advisories, Close-Time Dependent Notifications, and Dropped-Blocker Alignment

Implement the four data- and tool-layer improvements as strict T0 changes:

1. **`promoted: YYYY-MM-DD` frontmatter recording (`wsdoc/tickets.go`, `tickets_mutate.go`, `mcp/server_dispatch_tickets_playbook.go`):**
   - Pass `Today: time.Now().Format("2006-01-02")` into `TicketMoveOptions` in `server_dispatch_tickets_playbook.go:375-381` (mirroring the close handler at `:200`).
   - In `TicketsMove` (`tickets_mutate.go:200-371`), when `to == "ready"` and `Today != ""`, write `promoted: <YYYY-MM-DD>` via `writeFrontmatterField` (`tickets_mutate_sage_io.go:386-420`) after `prepareSageReviewForUpwardMove` (`:290`) and before `moveTicket` (`:327`) so rollback on move failure is inherited automatically and Sage body digests remain untouched.
   - Overwrite any existing `promoted:` on every `ready/` landing and leave it untouched on downward moves (per `(8004)`).
   - Parse optional `promoted` into `TicketInfo` (`wsdoc/tickets.go`, omitted when unset).
2. **Soft unstarted-ready backlog & staleness advisories (`wsdoc/tickets_mutate.go`, `mcp/server_tickets.go`, `mcp/server_dispatch_tickets_playbook.go`):**
   - Compute bounded, fail-open soft advisories (counting held `ready/` tickets too, per `(8003)`) when unleased `ready/` tickets reach `>= 5` OR any unleased `ready/` ticket has remained unstarted for `>= 3` days (using `promoted:` when present, and falling back to stem creation date explicitly labeled `created:` for legacy undated `ready/` tickets per `(7562)`).
   - Determine "unleased" per `(8000)` via `loadOwnershipView` (`mcp/ticket_index_view.go:35`) and `ownershipView.ownership` (`:124`).
   - Emit advisories as plain-text `tip:` lines on `tickets.move` (when landing in `ready/`, reusing `appendTip` and the existing ready-landing tip block at `tickets_mutate.go:351-368`, e.g. `blockedByPromotionWarning` at `:366`, printed by `formatTicketMutate` at `server_tickets.go:91-102`) and as footer lines on `tickets.query` text mode only (beside the existing `ticketScopeAnnotation` footer, `server_tickets.go:480`, appended at `server_dispatch_tickets_playbook.go:~163-165`) (within the `7680 B` discovery text budget), exposing only an optional per-ticket `promoted` field in JSON mode without wrapping the bare array, and emitting zero extra lines below thresholds.
3. **Close-time reverse-dependent notifications (`wsdoc/tickets_deps.go` or `tickets_mutate.go`, `mcp/server_tickets.go`, `mcp/server_dispatch_tickets_playbook.go`):**
   - After `TicketsClose` succeeds and the explicit `unlock()` runs (`server_dispatch_tickets_playbook.go:220`, before `formatTicketMutate("closed", result)` at `:221`), scan open ticket directories (`ready/`, `todo/`, `idea/`) for `blocked-by:` edges referencing the closed stem (fail-open).
   - Reuse `blockedByEntries` / `parseBlockedByEdge` (usage at `tickets_verify.go:159-160`) and an open-directory `scanTickets` / `TicketsFindPage` pass without `IncludeDone`/`IncludeDropped`.
   - When one or more open dependents match, attach them via `TicketMutateResult` (formatted via `formatTicketMutate`, `server_tickets.go:91-102`) as plain-text lines listing dependent stems and statuses:
     - On `status: "dropped"`: explicitly advise the lead to repoint/remove the `blocked-by:` edge or drop/re-scope each listed dependent.
     - On `status: "done"`: list the dependents whose prerequisite just landed (noting any stale `blocked-by:` reference is now satisfied).
4. **`.dropped/` blocker wording & whiteboard "blocker dropped" marker (`wsdoc/tickets_deps.go`, `wswhiteboard/waiting_on.go`, `view_build.go`, `render_assets.go`, `assets/page.tmpl`, `wsi18n/tables/*.json`):**
   - Keep `edgeLanded` (`tickets_deps.go:143-161`) accepting only `.done` for whole-ticket edges (safe dispatch block on `.dropped/`), and per `(8001)` split a `.dropped` case out of the generic whole-ticket reason string (`:150-151`) to explicitly instruct the lead to repoint/remove the `blocked-by:` edge or drop/re-scope the dependent ticket.
   - Keep `waiting_on.go:177-180,314` treating `dropped` as `Resolved=true` so waiting topics wake the lead, while adding a derived `HasDropped` / dropped-blocker marker across `WaitingView` (`waiting_on.go`), `view_build.go:281-296`, `render_assets.go:457-472`, `planUnblocked` nudge text (`waiting_on.go:339`), `assets/page.tmpl:23` (reusing existing CSS classes with zero JS/CSS changes per `(7562)`), and all 11 `wsi18n/tables/*.json` locale files so topics unblocked by a dropped ticket are never shown as identically completed `done` blockers.
5. **Compatibility record and verification:**
   - Add the next sequential T0 `**[Unreleased as of \`v0.56.2\`]**` scenario row to `ai-docs/manuals/release-compatibility.md` (per `(7560)`; latest row at HEAD is `92` at `:243`, and sibling `261225-feat-ready-promotion-signal-and-wb-state-rules` also adds a row, so take whichever number is next at merge time).
   - Verification:
     - `wsdoc` tests: `TicketsMove` to `ready/` writes `promoted: YYYY-MM-DD`, rolls back on failure, preserves Sage freshness, and `v0.56.2`-equivalent `frontmatterFromText` / `writeFrontmatterField` / `TicketsVerify` round-trips cleanly; `TicketsMove` to `todo/`/`idea/` does not write `promoted:`; `edgeLanded` / `DispatchBlockForEnv` keeps `.dropped/` blocked with actionable guidance; open-dir reverse-dependent finder detects `ready/`/`todo/`/`idea/` dependents without scanning `.done/`/`.dropped/` and fails open.
     - `mcp` tests: `tickets.move` to `ready/` and `tickets.query` text mode emit soft advisories at `>=5` unleased or `>=3d` unstarted (including legacy `created:` fallback) and emit nothing below thresholds; `tickets.query(format: "json")` preserves bare array/object shape with optional `promoted`; `tickets.close` (`done` and `dropped`) surfaces reverse dependents when present and stays unchanged when none; `TestDocReturnShapePreservesExistingSurfaces` passes untouched.
     - `wswhiteboard` & `wsi18n` tests: waiting topic with a dropped blocker stays `Resolved=true` while surfacing the dropped-blocker marker in `WaitingView`, rendered summary/template, and `planUnblocked` nudge text; all 11 locales pass i18n completeness tests.
     - Run targeted `go test -race` across `./internal/wsdoc/...`, `./internal/wswhiteboard/...`, `./internal/wsi18n/...`, and `./internal/mcp/...` (ticket/return-shape suites).

### Result (e126f71bb9) - 2026-12-25

Landed on `impl/develop/xbox-fool-manor`, range `6b1c9111aa..e126f71bb9` (spine `fcfe3827cd`, wsdoc `8cf7480f10`, mcp `80a6f9d362`, whiteboard+i18n `2602514d60`, compat Row 94 `dd31bf9bd9`, review repairs `8dffaa234b`/`5c387a25ef`/`e126f71bb9`).

- **`promoted:` date:** `TicketsMove` writes `promoted: <Today>` on every `ready/` landing. The write sits inside the settle/rollback window before `moveTicket`, and the MCP move handler passes `Today`. `TicketInfo.Promoted` is parsed (`promoted,omitempty`). Downward moves and an empty `Today` write nothing. `PartialMutationNotice` names only the writes that changed bytes (`settleMoveNotice`).
- **Soft unstarted-ready advisory:** `wsdoc.UnstartedReadyAdvisory` and `ReadyTicketAgeOf` fire at `>=5` unleased or `>=3d` unstarted. They use `promoted:` when present, otherwise the stem date labelled `created:`. The line is bounded (at most 3 named stems, then `+K more`). It is appended to the `tickets.move` (to ready) `tip:` line through `wsdoc.AppendTip`, reusing the guard's ownership view. It is also a `tickets.query` text-mode `tip:` footer that respects the listing's `assigned_to_me` and `unleased_or_mine` filters. Nothing is printed below thresholds.
- **Close-time dependents:** after `unlock()`, the close handler runs `wsdoc.FindOpenReverseDependents`, which scans only idea/todo/ready, never `boardByStem`, and fails open. It renders one `dependents:` line: "now satisfied" wording on `done`, repoint/remove/drop guidance on `dropped`. The list is capped at 10, and no line is printed when there are no dependents.
- **Dropped blockers:** `edgeLanded` keeps `.dropped/` blocking and gives whole-ticket edges an actionable `.dropped` reason. On the whiteboard, `WaitingView.HasDropped` maps to `TopicView.WaitingDropped`. The topic button renders amber with the `ask` icon and the `wb.waiting.blockerDropped` summary (all 11 locales). The unblocked nudge appends `blocker dropped: ticket:<stem>`. `Resolved`, `Ready` and the receipts are unchanged.
- **Compatibility:** T0 vs `v0.56.2`, recorded as `release-compatibility.md` Row 94 (Row 93 reserved by an unmerged branch).

Verification (head `e126f71bb9`):
- `go build ./...`: ok. `go vet` on wsdoc, mcp, wswhiteboard and wsi18n: clean.
- `go test -count=1 ./internal/wswhiteboard/ ./internal/wsi18n/ ./internal/wsdoc/` (local exec.locked): ok (430s / 13s / 34s).
- `go test -count=1 -timeout 50m ./internal/mcp/` (wsl-build, full non-race): ok (849s).
- An earlier full mcp run at `dd31bf9bd9` failed `TestTicketsQueryCatalogSignature` and `TestTicketsQueryAssignedToMeOmitsOthers`. Both were fixed in `5c387a25ef`.
- No `-race` run, per (7569): no concurrency, lock or shared-state code was touched.

Review: full, four `:large` lenses over `6b1c9111aa..dd31bf9bd9`. Round 1 raised 3 Important findings (correctness notice accuracy, performance double ownership load, test unleased predicate), all fixed. Round 2 (correctness `:large`, fresh reviewer) over `dd31bf9bd9..e126f71bb9` was clean.
