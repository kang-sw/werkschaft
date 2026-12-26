---
title: "화이트보드 룩·스레드 리워크 — 이벤트 1행 접기·토픽 요약·패널 헤더 유지·수평 페이저 독"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9d19f54a004b49c5
sage-review-completeness-reviewed: 9d19f54a004b49c5
promoted: 2026-12-26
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
- `(8290)` (Owner confirmed via WB `(7634)=ok` 2026-12-26): Compatibility tiers vs `v0.56.2`: `TopicDoc.Recap` JSON reuse = **T1** (schema stays v1; old binary displays defaults without mutating data, backed by an older-binary write-safety test); `<wb:panel title="...">` with hidden `recap=` alias + deprecation warning = **T0**; `<wb:reply about="...">` prompt/soft-warning tightening = **T0**; frontend look/sticky-header/auto-collapse/pager-dock changes = **T0** (`p440` syntax audit, `ai-docs/manuals/release-compatibility.md`).
- `(8291)` (Owner confirmed via WB `(7635)=ok` 2026-12-26): Expand all latest-version panels by default in open topics (keeping superseded historical versions and closed topics folded), persist folded state in client storage ONLY on explicit manual fold toggles, and ignore legacy auto-captured `folded: true` entries via key/version migration.
- `(8292)` (Owner confirmed via WB `(7636)=ok` 2026-12-26): Keep heavy HTML mockup iframes viewport-lazy (mount iframe content on near-viewport visibility while keeping the panel header expanded), honoring `frontend-authoring.md` / `performance.md` bounded residency (`wsResidencyLedger`, `render.go` iframe note).
- `(8293)` (Owner confirmed via WB `(7637)=ok` 2026-12-26): Keep `<wb:reply about="...">` tag/attribute unchanged, tighten `whiteboard-executor` / `whiteboard` shipped prompts and add a non-blocking soft warning when `<wb:reply>` responds without `about` where context is expected, heighten `.wb-rabout` visual contrast in Option A, and omit the `p446` mockup's synthetic `owner` row (`app.js:31`).
- `(8294)` (Owner confirmed via WB `(7638)=ok` 2026-12-26): Recompute horizontal-pager dock page grouping only on initial mount, open-item list changes, or major viewport height breakpoint changes (synchronizing active slide height and reporting dock height into bottom scroll/pill reserve).
- `(8295)` (Owner confirmed via WB `(7639)=ok`, `(7640)=a` 2026-12-26): Standalone 2-phase actionable `feat` ticket (`261226-feat-wb-look-thread-rework`), approved for immediate `ready/` promotion.
- `(8400)` [announced] (auto-confirmed from promotion fact grounding 2026-12-26; cites `(7626)=a`): `(7626)=a` supersedes `261113-feat-ws-whiteboard-topic-panels-and-log` `(240)=a` (panel `recap` replacing the `title` concept) and the `wb:recap` command retirement recorded in `972766abc8` (`store.go` doc comment); the topic recap returns as a `recap` attribute on `<wb:topic>`, not as a revived `<wb:recap>` command.
- `(8401)` [announced] (auto-confirmed from promotion fact grounding 2026-12-26; cites `(7595)=a`): `(7595)=a` supersedes the Fold Bar B `(2956)` exclusions in `foldEligible` (`68d0709f7b`, `stream_view.go#L122-L134`) — owner-answer and owner-settled (answered/commented) system events also fold into 1-line rows by default.
- `(8402)` [technical] (auto-confirmed from promotion fact grounding 2026-12-26): Setting or changing `<wb:topic recap>` reuses the existing `TopicDoc.RecapChanged`/`RecapAt` stamps and `Recency()` (`store.go#L316-L334`) with `261111-feat-ws-whiteboard-topic-recap` semantics (a changed recap is a topic change; unchanged text is a no-op) over introducing new recap timestamps — keeps BoardDB schema v1 and the T1 tier of `(8290)` unchanged.
- `(8403)` [technical] (auto-confirmed from design-review autonomous issue 2026-12-26): Soft-warning triggers — the missing-topic-recap warning fires once per topic per apply when the batch adds a panel version, a `wb:state` change, or a close and that topic's `<wb:topic>` group carries no `recap` attribute (an attribute repeating unchanged text counts as present; it is a no-op under `(8402)`); the missing-`about` warning fires only on `<wb:reply>` entries whose batch provenance `Entry.Inputs` (`entries.go#L62-L64`) decodes to at least one input element (raw `[]` marks an activation batch that delivered no inputs and must not warn; pin the `[]` case with a test). Both are visible `Out.Warnings` entries, fail-open (never refuse the write), and capped like `changedReplyWarnings` (16) — over unbounded heuristic "major update" detection, which is untestable.
- `(8404)` [announced] (auto-confirmed from design-review autonomous issue 2026-12-26; cites `261111-feat-ws-whiteboard-topic-recap` and `commands.go#L15-L18`): `recap=""` on `<wb:topic>` clears the stored topic recap (the retired `wb:recap` empty body cleared it), and a `<wb:topic>` group carrying only `recap` may hold no commands, as groups carrying only `label`/`tickets` already may.
- `(8405)` [announced] (auto-confirmed from design-review autonomous issue 2026-12-26; cites `(7595)=a`, `(7628)=a` and mockup `app.js#L140` `foldStrip`): The `Current` latest agent log (`stream_view.go#L360`) and ask-time system lines also fold, and consecutive foldable events stay grouped into one 1-line run row with a preview (Fold Bar B `system-run` identity, mockup `foldStrip`) rather than one row per event.
- `(8406)` [announced] (auto-confirmed from design-review autonomous issue 2026-12-26; cites `(8291)`, the 08:06 KST directive, and `(7626)=a`): `(8291)` and the no-auto-collapse directive supersede the "latest-three" open rule of `f057d07aa2` (its "earlier version never auto-opens" clause stays), and `(7626)=a` supersedes `261114-feat-ws-topic-latest-panel-recap-summary`'s always-latest head summary, which becomes the fallback when no topic recap is stored.
- Implementation compatibility tiers (worker, 2026-12-26, vs `v0.56.2`; restates `(8290)` for every touched cross-version surface): `TopicDoc.Recap`/`RecapChanged`/`RecapAt` JSON reuse by `<wb:topic recap>` = **T1** (BoardDB schema v1 unchanged; `TestTopicRecapOlderBinaryWriteSafety`); `summaryFormat` 7→8 = **T0** (derived display cache, rebuilt on read); `<wb:panel title>` + hidden `recap=` alias = **T0**; reply-about and missing-recap soft warnings (`Out.Warnings` text only) = **T0**; `whiteboard.query` additive `recap <at>:` header and `QueryTopic.Recap`/`RecapAt` JSON fields = **T0** (additive); MCP session-state topic rows listing recap-only topics = **T0**; no new live `Effect` fields or event shapes; client `localStorage` keys `ws.whiteboard.panels.v2` / `ws.dashboard.panelshut.v2` (v1 keys dropped, one-time reset accepted under `(8291)`) = **T0** (browser-local UI state); release-compatibility.md scenario rows 100–102 (renumbered from 99–101 when develop `7290918326` took row 99). Nothing above T2.
- Legacy stored topic recaps written before the `wb:recap` retirement (2026-11-13) now win the topic head again (worker, 2026-12-26, from Phase 1 review): accepted as the intended consequence of `(7626)=a`/`(8402)` key reuse; the missing-recap soft warning nudges the next major update to refresh it.
- **Rejected:**
  - Option B (Compact Card Thread) from `p446` — rejected in favor of Option A Minimal Thread `(7628)=a`.
  - Fixed viewport height cap with nested vertical scroll (`(7629)=a`) and collapsed-by-default short-pane dock (`(7629)=b`) — superseded by horizontal-snap paged dock `(7631)=a`.
  - Building a 2nd mockup pass before ticketing (`(7632)=b`) — rejected in favor of direct 2-phase implementation with live-source verification `(7632)=a`.
  - Renaming `<wb:reply>` to `<wb:comment>` or adding a `reply-for` tag rename — `<wb:comment>` already exists as an inbound user-selection input tag (`internal/wsinbox/selections.go`), `<wb:reply about="...">` already exists since `v0.56.2` and renders `.wb-rabout`, and renaming touches ~38 files with negative ROI.
  - Auto-expanding superseded historical panel versions alongside latest panels (`(8291)`) — rejected because it would explode topic height with old panel revisions.
  - Eagerly mounting every HTML mockup iframe on topic open (`(8292)`) — rejected to preserve bounded residency (`frontend-authoring.md` / `performance.md`).
  - Introducing a new `owner` board entry kind in this ticket (`(8293)`) — rejected to keep zero compatibility cost (T0) and avoid `<wb:selection><wb:comment>` collision.
  - Live re-packing horizontal-pager dock pages whenever a user opens a `^note` input (`(8294)`) — rejected because it would jump active questions mid-answer.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/skill-authoring.md` (declared for `agents-plugin-wsflow/rsrc/`)
- Convention: `ai-docs/manuals/wsflow-mirroring.md` (declared for `agents-plugin-wsflow/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)
- **Approved visual reference:** `ai-docs/assets/mockups/261226/wb-look-thread-rework/index.html` (Option A Minimal Thread, `develop` `4b63f7b8e3`). Live implementation must preserve the mockup's Option A visual rhythm while incorporating the Owner-approved deltas: live sticky panel header + frequent action buttons, horizontal-snap paged open-question dock, no auto-collapse, and no synthetic `owner` row.
- **Asset architecture:** Whiteboard frontend templates, CSS, and vanilla JS live directly under `agents-plugin-tool/internal/wswhiteboard/assets/` (embedded by `wswhiteboard/render_assets.go`) plus host dashboard wrappers under `agents-plugin-tool/internal/wsdashboard/assets/`; only `agents-plugin-tool/frontend/src/board-json/patch-morph.ts` touches live `.entry-panel` morphing.
- **Sticky stacking invariant:** Place the 1-2 line topic recap bar inside `.tophead` so `rail.js` (`--wb-topic-head-h` from `.tophead` height) automatically positions the sticky panel header (`.wb-panel-stuck`) underneath without overlap.
- **Open-question dock & batch-answer invariants:**
  - Keep `.wb-asks` exempt from `contain`/`content-visibility` skipping (`dashboard-board.css`).
  - Preserve `#reply-text`, `#ack-all`, and `VIRTUAL_ASK_SEL='.wb-asks'` DOM presence/uniqueness so global composer integration and batch answering (`form.js`, `answers.js`, `dashboard-composer*.js`) continue unchanged.
  - Report dock height into the existing bottom-reserve channel (`pill-ui.js` `.oq-wrap.wb-oq-bot` and `dashboard-board-anchor.js` `anchorBotReserve()` / `dashboard-board-scroll.js` ResizeObserver) so floating pills and scroll anchoring never overlap the dock.
- **Test hygiene:** Follow `testing.md` (condition-based Playwright/JS waits, `wstestutil.Wait*` in Go, no new ratchet baselines) and `policy.worker-race-test-scope` (targeted `-race` only where concurrency/locks/shared state are touched).

## Prior Decisions

- 261113-feat-ws-whiteboard-topic-panels-and-log (2026-11-13, Decisions): "Panel recap (240=a): a panel carries a `recap` attribute with an OPTIONAL payload; this replaces the earlier 'title' concept everywhere." — bearing: contradiction-candidate (acknowledged by (8400))
- 972766abc8 (2026-11-13, commit): "Recap fields remain readable for legacy snapshots; wb:recap is retired." — bearing: contradiction-candidate (acknowledged by (8400))
- 261111-feat-ws-whiteboard-topic-recap (2026-11-11, Decisions): "A recap change is a topic change, like a body change. A `wb:recap` that changes the stored recap bumps the topic's change time and recency (and so resets the stale-topic nudge)" — bearing: constrains
- 261114-feat-ws-topic-latest-panel-recap-summary (2026-11-16, Result): "Owner 2026-11-16 23:12 requested panel titles in the small head recap" — bearing: contradiction-candidate (acknowledged by (8406))
- 68d0709f7b (2026-12-08, commit): "Classification lives in foldEligible (stream_view.go): older logs (EntryView.Folds) plus system events that are not owner answers and whose item is nil or settled assumed/withdrawn." — bearing: contradiction-candidate (acknowledged by (8401))
- f057d07aa2 (2026-11-16, commit): "An earlier version never auto-opens, not even when it leads an open question; only latest versions follow the latest-three or question-leading open rules." — bearing: contradiction-candidate (acknowledged by (8406))
- 44e25bd75a (2026-11-16, commit): "feat(wswhiteboard): stack open asks at the topic card bottom" — bearing: supports
- 261220-feat-wb-granular-substep-panel-rule (2026-12-20, Decisions): "Compatibility tier: T0 transparent: Touches only shipped prompt Markdown under agents-plugin-wsflow/rsrc/, regenerated agents-plugin-wsflow/rsrc/manifest.json, and prompt regression tests" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wswhiteboard/{commands,entries,reply,store_apply,stream_view,range_rows,topic_facts,view_build,status}.go, internal/mcp/whiteboard_text.go, agents-plugin-wsflow/rsrc/whiteboard*/ prompts, wswhiteboard/assets and wsdashboard/assets JS/CSS/tmpl, frontend/src/board-json/patch-morph.ts |
| scope.surface | public-interface | shipped wb XML grammar (wb:topic recap attr, wb:panel title attr) and shipped prompt text; BoardDB TopicDoc.Recap reuse (T1) |
| scope.new_public_symbol | yes | recap attr on wb:topic (commands.go#L28 accepts only name/label/tickets today); title attr on wb:panel (commands.go#L32 accepts id/name/recap/src today) |
| scope.new_type_contract | yes | ws.whiteboard.panels client record key/version migration for explicit-fold-only persistence (stream-panels.js#L8 KEY, #L13 record validation); server structs reuse TopicDoc.Recap store.go#L316-L325 and Entry.Recap entries.go#L43 |
| scope.test_surface | new-files | new pager-dock/explicit-fold/sticky-stacking browser tests; existing panel_identity_test.go, fold_bar_test.go, latest_log_test.go, open_asks_browser_test.go, recap_*_test.go, reply_warnings_test.go (wswhiteboard), panel_shut_test.go, board_paired_panel_browser_test.go (wsdashboard) |
| complexity.reuse_points | confirmed | foldEligible stream_view.go#L122-L134 and page-fold.tmpl#L9; Out.Warnings chain store_apply.go#L68-L69 with changedReplyWarnings reply.go#L177; RecapHTML render.go#L602-L612; rail.js#L186-L189 --wb-topic-head-h; anchorBotReserve dashboard-board-anchor.js#L161 |
| complexity.side_effect_risk | high | default-open change applies to every open topic (stream_view.go#L348-L352, range_rows.go#L222-L230); legacy localStorage folded records re-applied at stream-panels.js#L69; dock height feeds pill/anchor reserves; iframe residency |
| risk.correctness | moderate | head precedence inverts view_build.go#L476-L480 and topic_facts.go#L373 (LatestSummary overrides doc.Recap today); fold classification changes foldEligible owner-answer exclusion; greedy page packing |
| risk.fit | moderate | Option A restyle must keep panel header actions in page.tmpl entry template and paired header page-pair.tmpl#L3 plus .wb-panel-stuck page-stream-paired.css#L65 L185-L189 |
| risk.test | moderate | existing harnesses pin current behavior: board-closed-chip.browser.cjs seeds ws.whiteboard.panels, board-json-anchor.browser.cjs covers .wb-oq-bot, latest_log_test.go covers keptLogs |
| risk.security_or_contract | moderate | T1 BoardDB schema v1 reuse board_db.go#L23 requires older-binary write-safety test; shipped prompt and manifest regen; legacy recap alias keeps testdata/pre_reply and testdata/pre_pairing JSON key recap |

## Phases

### Phase 1: Backend Syntax, Topic Recap Storage (T1), Panel Title Alias, Reply-About Discipline, Event Fold Model, and Default-Open Panels

Implement the backend grammar, BoardDB storage/view model, server default-open panel behavior, and mirrored shipped prompts required before the Phase 2 frontend rework.

**Scope:**
1. **Topic recap (`<wb:topic recap="...">`, T1):**
   - Extend whiteboard XML command grammar (`internal/wswhiteboard/commands.go`) to accept `recap` on `<wb:topic>` (today `<wb:topic>` accepts only `name`/`label` plus hidden `tickets`, `commands.go#L28`; no non-test code writes `TopicDoc.Recap` since `wb:recap` was retired in `972766abc8`; `RecapChanged`/`RecapAt` and `Recency()` already exist at `store.go#L316-L334`).
   - Persist and load topic recap on `TopicDoc.Recap` (reusing legacy `recap` JSON key in BoardDB schema v1, updating `board_db_write.go`, `board_db_display.go`, `board_revision.go`, `board_json.go`, `view_build.go`).
   - Populate `TopicView` head summary from stored `TopicDoc.Recap`, falling back to latest summary for legacy topics lacking a stored recap (today the precedence is reversed: `view_build.go#L476-L480` and `topic_facts.go#L373` let `LatestSummary()` (`entries.go#L99-L113`, panel `Recap` or log `Text`) override `doc.Recap`).
   - Move every head-summary consumer to the new precedence: `TopicView.Summary`/`RecapOpen`/`LegacyRecapOpen`/`RecapFolded` (`view.go#L366-L387`), the `recap:` body projection (`board_bodies.go#L51`), `wref.go#L147-L153`, and the `internal/mcp/workflow_manual.go` topic summaries (#L167).
   - `recap=""` clears the stored topic recap, and a recap-only `<wb:topic>` group may hold no commands (`(8404)`).
   - Bump `summaryFormat` (`board_db_display.go#L20`, currently `7`) whenever the persisted `topicFacts` selection or interpretation changes (head precedence, `LatestLogs`/`keptLogs`, topic-recap facts) so stale `display_summary` caches rebuild.
   - Emit a non-blocking soft warning when major topic updates omit refreshing the topic recap, with the trigger defined in `(8403)` (existing warning channel: `Out.Warnings` built at `store_apply.go#L68-L69`, e.g. `changedReplyWarnings` at `reply.go#L177`).
   - Add an older-binary write-safety / T1 compatibility test confirming legacy readers/writers do not lose data.
2. **Panel title rename (`<wb:panel title="...">`, T0):**
   - Make `title` the canonical attribute on `<wb:panel>` in grammar/schema (`commands.go`, `entries.go`), keeping legacy `recap=` accepted as a hidden alias that emits a deprecation warning while populating the same stored panel title field (today `entries.go#L236-L241` reads `recap`, requiring it on new panels and inheriting `latest.Recap` on patch; `status.go#L82-L87` re-renders the panel `recap` attr; the stored field is `Entry.Recap` with JSON key `recap` at `entries.go#L43`, pinned by `testdata/pre_reply` and `testdata/pre_pairing`).
3. **Reply context discipline (`<wb:reply about="...">`, T0):**
   - Keep `<wb:reply about="...">` tag and attribute unchanged (`reply.go`, `entries.go`).
   - Update shipped prompts and Go-embedded guidance (`agents-plugin-wsflow/rsrc/whiteboard/whiteboard.md` (`recap?=` at #L35, `about?=` at #L40), `rsrc/whiteboard-executor/whiteboard-executor.md` (#L30), `rsrc/lead-workflow-manual/vanilla-whiteboard.md`, `internal/mcp/whiteboard_text.go` (#L98), `internal/mcp/workflow_manual.go` (#L141), `agents-plugin-wsflow/rsrc/lead-mockup/lead-mockup.md` (#L76), the `recap` mentions at `whiteboard.md` #L6/#L65/#L74/#L81, the `<wb:topic>` group hint in `internal/wswhiteboard/commands.go#L28`, and any further `recap=` hit in shipped or embedded guidance found by grep) to require `<wb:topic recap>`, canonical `<wb:panel title>`, and 1-line `<wb:reply about="...">` question summaries when answering user comments/chat inputs; regenerate shipped manifest per `wsflow-mirroring.md` (`WS_REGEN_MANIFEST=1 go test ./internal/wsrsrc -run TestRegenerateShippedManifest`, `internal/wsrsrc/manifest_shipped_test.go#L50`). `internal/wsagent/ambient.go` and `internal/wsagent/whiteboard_only.go` contain no `recap`/`about` guidance today (grep, 2026-12-26).
   - Add a non-blocking soft warning if `<wb:reply>` omits `about` on user-response turns, with the trigger defined in `(8403)` (no such warning exists today; `about` parsing at `reply.go#L30-L32`). Tests that assert zero warnings while using `recap=` fixtures must stay green or migrate to `title=`.
4. **Server-side 1-line event folding & default-open active panels:**
   - Update server stream/fold model (`stream_view.go`, `topic_facts.go`, `range_rows.go`) so all non-reply, non-panel events (system events, logs, answer notices) fold by default into compact 1-line summary entries (removing the legacy "keep 3 verbose logs" behavior). Today `keptLogs = 3` (`topic_facts.go#L68`) applies to `IsLog()` entries only, and Fold Bar B `foldEligible` (`stream_view.go#L122-L134`) already groups older logs plus system events that are not owner answers, asks, or owner-settled (answered/commented) cards into one `details.system-run` row (`page-fold.tmpl#L9`); owner-answer/commented system events and the current agent log (`Current`, `stream_view.go#L360`) stay unfolded today. Per `(8401)` and `(8405)` these also fold, and consecutive foldable events stay grouped into one 1-line run row.
   - Remove the server-side newest-3-only panel expansion cap (`stream_view.go#L348-L352`, `range_rows.go#L222-L230`) so all latest-version panels in open topics default to `Open: true` while superseded historical panel versions and closed topics remain `Open: false`.

**Deferred to Phase 2:**
- Visual styling (Option A Minimal Thread CSS/template redesign), sticky panel header & `.wb-rabout` styling polish, client `localStorage` explicit-fold migration, viewport-lazy iframe handling, and the horizontal-snap paged open-question dock UI.

**Verification:**
- `go test ./internal/wswhiteboard ./internal/wsrsrc ./internal/mcp ./internal/wsdashboard` (including new T1 topic-recap persistence/fallback/older-binary safety tests, panel `title`/`recap` alias deprecation tests, 1-line event fold tests, and default-open panel tests; targeted `-race` only if touching shared concurrent stores).

### Result (1ea0139413) - 2026-12-26

Landed on `impl/develop/aqua-hefty-fox` (`3dfc76cf61..1ea0139413`, with integrate-first merge `803c532039` of develop `148380181f`):
- `ec84e0e22c` — `<wb:topic recap>` (visible group extra; `recap=""` clears; recap-only group allowed) stored on `TopicDoc.Recap` with `RecapChanged`/`RecapAt`/`Recency()` semantics of `(8402)`; stored recap now wins the head over `LatestSummary()` in `TopicView.Summary`/`RecapAt`, `RecapHTML`, `board_bodies` recap fragment, `page.tmpl` (`.SummaryHead`), `wref`, `whiteboard.query` (new `recap <at>:` header, `QueryTopic.Recap`/`RecapAt`), and MCP session-state rows; new `TopicView.TopicRecap()`/`SummaryHead()` accessors for Phase 2; `summaryFormat` 7→8; missing-recap soft warning (`recap_topic.go`, cap 16); T1 older-binary write-safety test.
- `4b9a6e11d5` — `<wb:panel title>` canonical, `recap=` hidden alias with deprecation warning (title wins when both), stored field/JSON key `Entry.Recap`/`recap` unchanged; reply-about soft warning; Go-embedded guidance (workflow-manual quick card, lead-mockup replacer) updated.
- `0cbc03abad` — every log/system event (owner answers, settled cards, ask-time lines, answer notices, the `Current` log) folds into grouped 1-line `details.system-run` runs carrying ordered `Members`; replies/panels never fold; `keptLogs`/`LatestLogs` removed; every latest panel in an open topic is `Open` (latest-three cap removed in `stream_view.go` and `range_rows.go`; superseded versions and closed topics stay folded).
- `40e62fa671` — shipped prompts (`whiteboard.md`, `whiteboard-executor.md`, `vanilla-whiteboard.md`, `lead-mockup.md`) teach topic `recap`, panel `title`, reply `about`; manifest regenerated; `whiteboard.md` trimmed to stay under the 9600 B executor-read cap; release-compatibility rows 99–101. `8f4b59b4ee` regenerated the board-json golden.
- `1ea0139413` — review repairs: reply-about warning judges batch provenance (Inputs are stamped only on a batch's first fresh entry) with a real `BoardDB.Apply` stamp test; missing-recap warning skipped for sub-lead `StatusAuthor` writes; no-op `wb:state` no longer warns; own alias-warning cap; newest-first floor-bounded scan.

Verification: `go build ./...` ok; full non-race `go test ./internal/wswhiteboard` ok (also after `1ea0139413`); full non-race `./internal/wsdashboard` ok after golden regen; full non-race `./internal/mcp` ok (wsl-build); `./internal/wsrsrc` ok locally; `npm run --prefix frontend verify` 0 failures after the develop merge. Review: full, 4 `:large` lenses over `3dfc76cf61..803c532039` (fit/performance clean; correctness 2 Important, test 1 Important — same reply-about root cause plus sub-lead recap warning), Round 2 correctness+test over `684dc15936..1ea0139413` clean. Browser harnesses pinning the old fold/open behaviour were updated in Phase 2 (`684dc15936`); `TestBoardClosedPageChipBrowser`, `TestTopicRangeGapBrowser` final-rows (x4) and regression-F2 fail identically at base `3dfc76cf61` (pre-existing).

#### Edition (35db0a1891) - 2026-12-26

Integrating develop `7290918326` (merge `35db0a1891`) kept develop's release-compatibility row 99 (ws/curl, cited by `261224-feat-ws-curl-domain-auth-store-and-secret-modal`); this ticket's scenario rows cited above as 99–101 are now rows 100–102 (next free row 103).

### Phase 2: Live-Source Frontend Look Rework (Option A), Sticky Panel Header Preservation, Explicit-Fold Storage, and Horizontal-Snap Pager Dock

Sequentially depends on Phase 1's landed `### Result` (topic recap view fields, `title` rendering, 1-line event fold model, server default-open panels).

**Scope:**
1. **Option A Minimal Thread look & unified reply+panel turn:**
   - Restyle templates and CSS under `internal/wswhiteboard/assets/` and `internal/wsdashboard/assets/` to match Option A Minimal Thread in `ai-docs/assets/mockups/261226/wb-look-thread-rework/index.html` (both dark and light themes, token discipline per `dashboard-style.md`): calm borderless tonal hierarchy, compact 1-line folded non-reply/non-panel event rows with expand-on-demand, unified paired `<wb:reply>` + `<wb:panel>` turn, prominent `.wb-rabout` 1-line question-summary quote above replies, and no synthetic `owner` entry row.
2. **Sticky topic recap bar + preserved sticky panel header & action buttons:**
   - Render the 1-2 line topic recap inside `.tophead` so `--wb-topic-head-h` in `rail.js` automatically offsets sticky panel headers underneath.
   - Preserve the live sticky panel header (`.wb-panel-stuck`) and all frequently used panel action buttons in both unstuck and stuck states as appropriate (`.pfmention` note/comment button, `.d-max`/`.d-min` maximize/restore, `.pdg-chip` diff, `.pfver` version, `#pN` ref link, `.d-zoom-grp` zoom, `.pmark`/`.pchev` manual fold toggle, `.bpc-pill-slot`).
3. **Eliminate client-side auto-collapse persistence & keep heavy iframes lazy:**
   - Update `stream-panels.js` (today `record()` at `#L47-L55` stores `folded: !isPanelOpen(...)` on first sight, `#L69` re-applies stored state, `legacy()` at `#L33-L46` migrates `ws.dashboard.panelshut`) (and legacy `dashboard.js` `ws.dashboard.panelshut` handling at `dashboard.js#L382-L414` plus `patch-morph.ts` if needed) so folded state is persisted ONLY when the user explicitly clicks a fold control, never when capturing initial/server states, and migrate/ignore legacy auto-captured `folded: true` records. `capturePanels` (`#L95`), `restoreSnapshot` (`#L102`), and `legacy()` must also stop recording server-closed panels as folded. A key/version bump cannot tell auto-captured records from genuine manual folds, so pre-migration manual folds and `read`/`seen` marks (`#L13`, `#L51`) reset once; this is accepted under `(8291)`.
   - Ensure heavy HTML mockup iframes remain viewport-lazy while their panel headers stay expanded by default (no double-click collapse).
4. **Horizontal-snap paged open-question dock:**
   - Replace vertical-scrolling/normal-flow openasks layout with a bottom sticky horizontal-snap paged dock:
     - Greedy sequential packing in creation order within a viewport height budget, guaranteeing at least 1 item per page (packing consecutive short `check`/`announced`/`technical` rows together while tall `policy` cards get their own page).
     - Prev/next buttons, CSS horizontal snap (`scroll-snap-type: x mandatory`, `overscroll-behavior-x: contain`), active-slide container height sync, compact answered-vs-unanswered progress indicator strip across pages, and a dock collapse/expand toggle.
     - Recompute page grouping only on mount, open-item list change, or major height breakpoint change (never mid-edit when expanding a `^note` input); do not auto-advance on chip click.
     - Keep all ask cards mounted in `.wb-asks` (`#reply-text`, `#ack-all`, `VIRTUAL_ASK_SEL='.wb-asks'` intact) and report dock height into `pill-ui.js` and `dashboard-board-anchor.js` bottom-reserve channels.

**Verification:**
- Live-source UI verification per `ai-docs/manuals/live-ui-workflow.md` (`dashboard-style.md`, `frontend-authoring.md`), including side-by-side visual capture comparison (dark + light, desktop + short viewport) against `ai-docs/assets/mockups/261226/wb-look-thread-rework/index.html` (Option A) explicitly verifying all Owner-approved deltas (sticky panel header + frequent action buttons, horizontal-snap paged dock with check packing & zero nested vertical scroll, no auto-collapse, no synthetic `owner` row).
- Go/JS/Playwright tests covering `internal/wswhiteboard` and `internal/wsdashboard` (including `panel_identity_test.go`, `panel_shut_test.go`, `open_asks_browser_test.go`, `fold_bar_test.go`, `history_fold_bar_browser_test.go`, `board_paired_panel_browser_test.go`, the `board-closed-chip.browser.cjs` harness that seeds `ws.whiteboard.panels`, the `board-json-anchor.browser.cjs` harness that covers `.wb-oq-bot`, and new browser tests for horizontal-snap pager dock, height-budget packing, explicit-fold persistence, and sticky header stacking).
