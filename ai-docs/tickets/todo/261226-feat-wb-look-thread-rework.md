---
title: "화이트보드 룩·스레드 리워크 — 이벤트 1행 접기·토픽 요약·패널 헤더 유지·수평 페이저 독"
---

# Whiteboard Look and Thread Rework: 1-Line Event Folding, Topic Recap, Preserved Panel Header, No Auto-Collapse, and Horizontal Pager Dock

## Background

The live whiteboard thread view currently suffers from four compounding readability and interaction regressions:
1. Non-reply, non-panel events (system status transitions, logs, recorded-answer notices) consume full vertical blocks and drown out actual `<wb:reply>` and `<wb:panel>` turns.
2. Topic recap still relies on retired/legacy fallback text rather than a first-class topic-level recap attribute, while `<wb:panel recap="...">` uses the name `recap` for what is semantically a panel title.
3. Active panels collapse unexpectedly on their own because the server defaults only the newest 3 panels open (`stream_view.go`, `range_rows.go`) and client storage (`stream-panels.js` `ws.whiteboard.panels` / legacy `ws.dashboard.panelshut`) freezes those server-closed defaults as persisted `folded: true` records, forcing double-click actions to read panels.
4. Open questions sit in normal scroll flow below the thread (or, in a naive fixed-height sticky box, introduce nested vertical scrolling that traps trackpad scrolling).

An interactive visual comparison mockup was built and reviewed by the Owner at `ai-docs/assets/mockups/261226/wb-look-thread-rework/index.html` (`develop` `4b63f7b8e3`, mounted as whiteboard panel `p446`). The Owner selected Option A (Minimal Thread) with explicit refinements: preserve the live whiteboard's sticky panel header and frequently used panel header action buttons, remove automatic panel collapsing, keep `<wb:reply about="...">` rather than renaming to `<wb:comment>`, and use a horizontal-snap paged open-question dock instead of nested vertical scroll.

## Decisions

- `(7595)=a` (Owner confirmed 2026-12-26): Fold all non-reply, non-panel events (system events, logs, answer-recorded notices) into compact 1-line summary rows by default.
- `(7596)=a` (Owner confirmed 2026-12-26): Apply full thread diet (1-line event folding, calmer typography/hierarchy, reduced visual chrome).
- `(7598)=a` (Owner confirmed 2026-12-26): Keep open questions anchored at the bottom of the topic with batch answering intact, and unify paired `<wb:reply>` + `<wb:panel>` into one cohesive turn.
- `(7599)=a` (Owner confirmed 2026-12-26): Compare two visual mockups side-by-side before ticketing (completed at `ai-docs/assets/mockups/261226/wb-look-thread-rework/index.html`).
- `(7626)=a` (Owner confirmed 2026-12-26; supersedes `(7597)=a`): Adopt topic-level recap and panel-title syntax:
  - Add `<wb:topic recap="...">` persisted on `TopicDoc.Recap` (reusing the legacy `recap` JSON key in BoardDB schema v1) and display a compact 1-2 line recap bar inside the sticky topic header, falling back to the latest summary for legacy topics without a stored topic recap, and emitting a non-blocking soft warning when major topic updates omit refreshing the topic recap.
  - Rename `<wb:panel recap="...">` to `<wb:panel title="...">`, keeping legacy `recap=` accepted as a hidden alias with a deprecation warning.
- `(7628)=a` (Owner confirmed 2026-12-26, with note): Adopt **Option A (Minimal Thread)** from `ai-docs/assets/mockups/261226/wb-look-thread-rework/index.html` as the base visual look, **explicitly preserving the live whiteboard's sticky panel header and frequently used panel header action buttons** (panel note/comment trigger, maximize/restore, diff chip, version badge, ref link, zoom controls, manual fold toggle) that were omitted in the `p446` mockup.
- `(7631)=a` (Owner confirmed 2026-12-26; supersedes `(7629)=a`): Implement the bottom open-question dock as a **horizontal-snap paged dock** that eliminates nested vertical scroll:
  - Show at least 1 open question per page at natural height; pack consecutive short items (`check`, compact `announced`/`technical`) onto a single page within a height budget in creation order (greedy sequential packing).
  - Navigate pages via prev/next buttons and horizontal snap scrolling (`scroll-snap-type: x mandatory`, `overscroll-behavior-x: contain`) with a compact per-page/item answered-vs-unanswered progress indicator strip and a dock collapse/expand toggle (`열린 질문 N건 ▾`) for reading the thread above on short viewports.
  - Do NOT auto-advance immediately upon clicking an option chip (preserve editing and `^note` memo entry); keep all ask cards mounted in the DOM so batch answering (`#reply-text`, `#ack-all`) remains intact.
- `(7632)=a` (Owner confirmed 2026-12-26): Proceed directly to a 2-phase implementation ticket (Phase 1 backend/prompts + Phase 2 live-source frontend) rather than building a 2nd mockup pass.
- Owner directive (2026-12-26 08:06 KST): Remove automatic panel collapsing so active panels do not silently fold on their own and force double-click actions; keep manual panel fold controls intact.
- **Rejected:**
  - Option B (Compact Card Thread) from `p446` — rejected in favor of Option A Minimal Thread `(7628)=a`.
  - Fixed viewport height cap with nested vertical scroll (`(7629)=a`) and collapsed-by-default short-pane dock (`(7629)=b`) — superseded by horizontal-snap paged dock `(7631)=a`.
  - Building a 2nd mockup pass before ticketing (`(7632)=b`) — rejected in favor of direct 2-phase implementation with live-source verification `(7632)=a`.
  - Renaming `<wb:reply>` to `<wb:comment>` or adding a `reply-for` tag rename — `<wb:comment>` already exists as an inbound user-selection input tag (`internal/wsinbox/selections.go`), `<wb:reply about="...">` already exists since `v0.56.2` and renders `.wb-rabout`, and renaming touches ~38 files with negative ROI.

## Open Decision Queue

Last ID: (8295)

- (8290) [open] [announced] Compatibility tiers vs `v0.56.2`: `TopicDoc.Recap` JSON reuse = T1 (schema stays v1; old binary displays defaults without mutating data, backed by an older-binary write-safety test); `<wb:panel title="...">` with hidden `recap=` alias + deprecation warning = T0; `<wb:reply about="...">` prompt/soft-warning tightening = T0; frontend look/sticky-header/auto-collapse/pager-dock changes = T0.
  - Citation: `p440` syntax audit (`wb-look-topic-recap-syntax-audit`) and `ai-docs/manuals/release-compatibility.md`.
- (8291) [open] [technical] Expand all latest-version panels by default in open topics (keeping superseded historical versions and closed topics folded), persist folded state in client storage ONLY on explicit manual fold toggles, and ignore legacy auto-captured `folded: true` entries via key/version migration over also auto-expanding superseded historical versions — eliminates unexpected auto-collapse double clicks without exploding topic height with old panel revisions.
- (8292) [open] [technical] Keep heavy HTML mockup iframes viewport-lazy (mount iframe content on near-viewport visibility while keeping the panel header expanded) over eagerly mounting every iframe on topic open — avoids double-click auto-collapse while honoring `frontend-authoring.md` / `performance.md` bounded residency (`wsResidencyLedger`, `render.go` iframe note).
- (8293) [open] [technical] Keep `<wb:reply about="...">` tag/attribute unchanged, tighten `whiteboard-executor` / `whiteboard` shipped prompts and add a non-blocking soft warning when `<wb:reply>` responds without `about` where context is expected, heighten `.wb-rabout` visual contrast in Option A, and omit the `p446` mockup's synthetic `owner` row (`app.js:31`) over introducing a new `owner` board entry kind in this ticket — zero compatibility cost (T0) and avoids `<wb:selection><wb:comment>` collision.
- (8294) [open] [technical] Recompute horizontal-pager dock page grouping only on initial mount, open-item list changes, or major viewport height breakpoint changes (synchronizing active slide height and reporting dock height into bottom scroll/pill reserve) over live re-packing whenever a user opens a note input — prevents active questions from jumping mid-answer while keeping bottom pills and scroll anchoring overlap-free.
- (8295) [open] [announced] Ticket placement: draft as `ai-docs/tickets/todo/261226-feat-wb-look-thread-rework.md` (standalone 2-phase actionable `feat` ticket) and promote to `ready/` upon Owner policy approval.

## Constraints

- **Implementation Conventions manuals (read before editing matching paths):**
  - `agents-plugin-wsflow/`, `agents-plugin-tool/`: `ai-docs/manuals/shipped-surface-boundary.md`
  - `agents-plugin-wsflow/rsrc/`, `agents-plugin-wsflow/skills/`: `ai-docs/manuals/skill-authoring.md`
  - `agents-plugin-wsflow/`: `ai-docs/manuals/wsflow-mirroring.md` (regenerate shipped manifest via `WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -run TestRegenerateShippedManifest`)
  - `agents-plugin-tool/internal/`: `ai-docs/manuals/release-compatibility.md`
  - `agents-plugin-tool/`: `ai-docs/manuals/performance.md`
  - `agents-plugin-tool/`: `ai-docs/manuals/testing.md` (unified test-wait criteria; no new ratchet baselines)
  - `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`: `ai-docs/manuals/dashboard-style.md`
  - `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`: `ai-docs/manuals/frontend-authoring.md`
  - `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`: `ai-docs/manuals/live-ui-workflow.md`
- **Approved visual reference:** `ai-docs/assets/mockups/261226/wb-look-thread-rework/index.html` (Option A Minimal Thread, `develop` `4b63f7b8e3`). Live implementation must preserve the mockup's Option A visual rhythm while incorporating the Owner-approved deltas: live sticky panel header + frequent action buttons, horizontal-snap paged open-question dock, no auto-collapse, and no synthetic `owner` row.
- **Asset architecture:** Whiteboard frontend templates, CSS, and vanilla JS live directly under `agents-plugin-tool/internal/wswhiteboard/assets/` (embedded by `wswhiteboard/render_assets.go`) plus host dashboard wrappers under `agents-plugin-tool/internal/wsdashboard/assets/`; only `agents-plugin-tool/frontend/src/board-json/patch-morph.ts` touches live `.entry-panel` morphing.
- **Sticky stacking invariant:** Place the 1-2 line topic recap bar inside `.tophead` so `rail.js` (`--wb-topic-head-h` from `.tophead` height) automatically positions the sticky panel header (`.wb-panel-stuck`) underneath without overlap.
- **Open-question dock & batch-answer invariants:**
  - Keep `.wb-asks` exempt from `contain`/`content-visibility` skipping (`dashboard-board.css`).
  - Preserve `#reply-text`, `#ack-all`, and `VIRTUAL_ASK_SEL='.wb-asks'` DOM presence/uniqueness so global composer integration and batch answering (`form.js`, `answers.js`, `dashboard-composer*.js`) continue unchanged.
  - Report dock height into the existing bottom-reserve channel (`pill-ui.js` `.oq-wrap.wb-oq-bot` and `dashboard-board-anchor.js` `anchorBotReserve()` / `dashboard-board-scroll.js` ResizeObserver) so floating pills and scroll anchoring never overlap the dock.
- **Test hygiene:** Follow `testing.md` (condition-based Playwright/JS waits, `wstestutil.Wait*` in Go, no new ratchet baselines) and `policy.worker-race-test-scope` (targeted `-race` only where concurrency/locks/shared state are touched).

## Phases

### Phase 1: Backend Syntax, Topic Recap Storage (T1), Panel Title Alias, Reply-About Discipline, Event Fold Model, and Default-Open Panels

Implement the backend grammar, BoardDB storage/view model, server default-open panel behavior, and mirrored shipped prompts required before the Phase 2 frontend rework.

**Scope:**
1. **Topic recap (`<wb:topic recap="...">`, T1):**
   - Extend whiteboard XML command grammar (`internal/wswhiteboard/commands.go`) to accept `recap` on `<wb:topic>`.
   - Persist and load topic recap on `TopicDoc.Recap` (reusing legacy `recap` JSON key in BoardDB schema v1, updating `board_db_write.go`, `board_db_display.go`, `board_revision.go`, `board_json.go`, `view_build.go`).
   - Populate `TopicView` head summary from stored `TopicDoc.Recap`, falling back to latest summary for legacy topics lacking a stored recap.
   - Emit a non-blocking soft warning when major topic updates (e.g. new/updated panels or state transitions) omit refreshing the topic recap.
   - Add an older-binary write-safety / T1 compatibility test confirming legacy readers/writers do not lose data.
2. **Panel title rename (`<wb:panel title="...">`, T0):**
   - Make `title` the canonical attribute on `<wb:panel>` in grammar/schema (`commands.go`, `entries.go`), keeping legacy `recap=` accepted as a hidden alias that emits a deprecation warning while populating the same stored panel title field.
3. **Reply context discipline (`<wb:reply about="...">`, T0):**
   - Keep `<wb:reply about="...">` tag and attribute unchanged (`reply.go`, `entries.go`).
   - Update shipped prompts and Go-embedded guidance (`agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md`, `rsrc/whiteboard-executor/whiteboard-executor.md`, `rsrc/lead-workflow-manual/vanilla-whiteboard.md`, `internal/mcp/whiteboard_text.go`, `internal/wsagent/ambient.go`, `internal/wsagent/whiteboard_only.go`, etc.) to require `<wb:topic recap>`, canonical `<wb:panel title>`, and 1-line `<wb:reply about="...">` question summaries when answering user comments/chat inputs; regenerate shipped manifest per `wsflow-mirroring.md`.
   - Add a non-blocking soft warning where appropriate if `<wb:reply>` omits `about` on user-response turns.
4. **Server-side 1-line event folding & default-open active panels:**
   - Update server stream/fold model (`stream_view.go`, `topic_facts.go`, `range_rows.go`) so all non-reply, non-panel events (system events, logs, answer notices) fold by default into compact 1-line summary entries (removing the legacy "keep 3 verbose logs" behavior).
   - Remove the server-side newest-3-only panel expansion cap (`stream_view.go`, `range_rows.go`) so all latest-version panels in open topics default to `Open: true` while superseded historical panel versions and closed topics remain `Open: false`.

**Deferred to Phase 2:**
- Visual styling (Option A Minimal Thread CSS/template redesign), sticky panel header & `.wb-rabout` styling polish, client `localStorage` explicit-fold migration, viewport-lazy iframe handling, and the horizontal-snap paged open-question dock UI.

**Verification:**
- `go test ./internal/wswhiteboard ./internal/wsrsrc ./internal/mcp ./internal/wsdashboard` (including new T1 topic-recap persistence/fallback/older-binary safety tests, panel `title`/`recap` alias deprecation tests, 1-line event fold tests, and default-open panel tests; targeted `-race` only if touching shared concurrent stores).

### Phase 2: Live-Source Frontend Look Rework (Option A), Sticky Panel Header Preservation, Explicit-Fold Storage, and Horizontal-Snap Pager Dock

Sequentially depends on Phase 1's landed `### Result` (topic recap view fields, `title` rendering, 1-line event fold model, server default-open panels).

**Scope:**
1. **Option A Minimal Thread look & unified reply+panel turn:**
   - Restyle templates and CSS under `internal/wswhiteboard/assets/` and `internal/wsdashboard/assets/` to match Option A Minimal Thread in `ai-docs/assets/mockups/261226/wb-look-thread-rework/index.html` (both dark and light themes, token discipline per `dashboard-style.md`): calm borderless tonal hierarchy, compact 1-line folded non-reply/non-panel event rows with expand-on-demand, unified paired `<wb:reply>` + `<wb:panel>` turn, prominent `.wb-rabout` 1-line question-summary quote above replies, and no synthetic `owner` entry row.
2. **Sticky topic recap bar + preserved sticky panel header & action buttons:**
   - Render the 1-2 line topic recap inside `.tophead` so `--wb-topic-head-h` in `rail.js` automatically offsets sticky panel headers underneath.
   - Preserve the live sticky panel header (`.wb-panel-stuck`) and all frequently used panel action buttons in both unstuck and stuck states as appropriate (`.pfmention` note/comment button, `.d-max`/`.d-min` maximize/restore, `.pdg-chip` diff, `.pfver` version, `#pN` ref link, `.d-zoom-grp` zoom, `.pmark`/`.pchev` manual fold toggle, `.bpc-pill-slot`).
3. **Eliminate client-side auto-collapse persistence & keep heavy iframes lazy:**
   - Update `stream-panels.js` (and legacy `dashboard.js` `ws.dashboard.panelshut` handling plus `patch-morph.ts` if needed) so folded state is persisted ONLY when the user explicitly clicks a fold control, never when capturing initial/server states, and migrate/ignore legacy auto-captured `folded: true` records.
   - Ensure heavy HTML mockup iframes remain viewport-lazy while their panel headers stay expanded by default (no double-click collapse).
4. **Horizontal-snap paged open-question dock:**
   - Replace vertical-scrolling/normal-flow openasks layout with a bottom sticky horizontal-snap paged dock:
     - Greedy sequential packing in creation order within a viewport height budget, guaranteeing at least 1 item per page (packing consecutive short `check`/`announced`/`technical` rows together while tall `policy` cards get their own page).
     - Prev/next buttons, CSS horizontal snap (`scroll-snap-type: x mandatory`, `overscroll-behavior-x: contain`), active-slide container height sync, compact answered-vs-unanswered progress indicator strip across pages, and a dock collapse/expand toggle.
     - Recompute page grouping only on mount, open-item list change, or major height breakpoint change (never mid-edit when expanding a `^note` input); do not auto-advance on chip click.
     - Keep all ask cards mounted in `.wb-asks` (`#reply-text`, `#ack-all`, `VIRTUAL_ASK_SEL='.wb-asks'` intact) and report dock height into `pill-ui.js` and `dashboard-board-anchor.js` bottom-reserve channels.

**Verification:**
- Live-source UI verification per `ai-docs/manuals/live-ui-workflow.md` (`dashboard-style.md`, `frontend-authoring.md`), including side-by-side visual capture comparison (dark + light, desktop + short viewport) against `ai-docs/assets/mockups/261226/wb-look-thread-rework/index.html` (Option A) explicitly verifying all Owner-approved deltas (sticky panel header + frequent action buttons, horizontal-snap paged dock with check packing & zero nested vertical scroll, no auto-collapse, no synthetic `owner` row).
- Go/JS/Playwright tests covering `internal/wswhiteboard` and `internal/wsdashboard` (including `panel_identity_test.go`, `panel_shut_test.go`, `open_asks_browser_test.go`, `fold_bar_test.go`, `history_fold_bar_browser_test.go`, `board_paired_panel_browser_test.go`, and new browser tests for horizontal-snap pager dock, height-budget packing, explicit-fold persistence, and sticky header stacking).
