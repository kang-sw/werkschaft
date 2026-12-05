---
title: 한눈에 보기 좌측 여백 연관 에이전트 와이드 리본 및 종료 세션 V4-B 초압축 스트립
related:
  261203-refactor-ws-dashboard-board-overview-translucent-overlay: standalone translucent Overview overlay (overview.js, dashboard-overview.css) and 4-column Quick Look invariants this feature extends without disturbing
  261201-feat-ws-whiteboard-topic-agent-relate: resident <wb:relate> topic-agent index (wswhiteboard/agent_relations.go) and BoardAgentStamp boundary (mcp/dashboard_agent_relations.go) this feature reads from memory
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 768a08800df5fca9
sage-review-completeness-reviewed: 768a08800df5fca9
completed: 2026-12-05
---

# Overview Left-Gutter Related Agents: A1 Refined Wide Telemetry Ribbons and V4-B Fixed-Height Ended-Session Strip

## Background

The whiteboard Overview ("한 눈에 보기") overlay (`agents-plugin-tool/internal/wsdashboard/assets/overview.js`, `dashboard-overview.css`) currently renders a single column of topic summary cards aligned over `#bcol`. On 2-, 3-, and 4-column wide layouts, the space to the left of `#bcol` remains unused translucent scrim while Overview is open. Meanwhile, `<wb:relate>` (`261201-feat-ws-whiteboard-topic-agent-relate`) already maintains a resident in-memory topic-to-agent relation index (`wswhiteboard.BoardDB.agentRelationsLocked`, `agents-plugin-tool/internal/wswhiteboard/agent_relations.go:187-269`) and binds memory-only agent records and live snapshots (`agents-plugin-tool/internal/mcp/dashboard_agent_relations.go:19-107`), yet Overview cards surface none of those active or recently ended agents.

Users reviewing a multi-topic whiteboard in Overview need to see at a glance which active subagents are working on each topic (their live phase, context window pressure, compaction count, and worktree/branch context), how many historical/closed sessions contributed to the topic without causing Overview row heights to jump, and jump directly to or inspect any active or ended session.

The settled interactive visual and interaction reference is `ai-docs/assets/mockups/261205/overview-side-agents-v4/index.html` (with sibling `styles.css`, `app.js`, and `mock-api.js`) — specifically **Variant V4-B**.

## Decisions

### Confirmed Owner Policy Decisions (All Settled)

- **Scope (`(2309)=a`):** Surface related agents beside Overview topic cards inside the existing translucent Overview overlay. A dedicated full-page agent map is out of scope and deferred.
  - *Rejected:* Building a separate full-page agent map screen before integrating live/ended related agents into Overview.
- **Spatial Placement (`(2311)=b`):** On 2-, 3-, and 4-column wide layouts where Overview leaves horizontal space to the left of `#bcol`, render related agents in a left gutter outside the Overview topic card column, scroll-locked in a single shared scroll container with zero-frame lag. On narrow / 1-column layouts where sufficient left gutter width is unavailable, fall back cleanly to compact inline agent pills inside `.d-ov-card`.
  - *Rejected:* Embedding full telemetry ribbons inside `.d-ov-card` on wide layouts (bloats topic card height and wastes the open left scrim).
- **Active Session Presentation (`(2354)=a` — Layout A, A1 Refined Calm Tone):** Render active/running related agents as wide telemetry ribbons (`.d-ov-ribbon`, up to `790px` wide) in Werkschaft's low-saturation borderless tonal style (avoiding rainbow color clutter):
  - Status dot + short refined status label matching Session Rail tone (e.g., Thinking / Running tool / Replying / Compacting / Waiting / Permission),
  - **16px SVG Context Window Ring** + percentage + **compaction count** (key work-length indicator), with warm (`>=65%`) and hot (`>=85%`) thresholds,
  - Worktree, branch, cached modified-file count, cached upstream-ahead commit count, and quiet exec/mail indicators rendered in calm low-saturation typography (`tabular-nums`),
  - Active nested child subagents rendered indented directly underneath their parent ribbon as compact 2-row `.d-ov-child-strip` rows.
- **Ended / Closed Session Presentation (`(2370)=a` + `(2372)=b` — Variant V4-B):**
  - Keep active/running sessions prominent as A1 wide telemetry ribbons while showing recently ended/closed sessions in a **strictly single-row, fixed `28px`-height strip** directly below the topic's active ribbons (or alone when only ended sessions exist).
  - Use **V4-B**: a clickable session-breadth summary pill paired with a `26px`-tall capsule tray of ultra-compact `21px` icon + status-dot + short-role pills that expand inline on `:hover` / `:focus-visible` (`max-width: 0 -> 130px`, `opacity: 0 -> 1`) with deterministic reserved hover headroom and a `+N` overflow pill so neighboring Overview row heights **never jump or jitter**.
  - Clicking any active ribbon, child strip, ended pill, summary pill, or `+N` overflow pill opens a unified **Quick Inspector** popover (Detail View for an individual session with direct jump to `/s/<reply-id>`, jump to topic, and gated interrupt/close for live agents; Ended Overflow List View when triggered from the summary or `+N` pill, with drill-down into Detail View).

### Compatibility Tier Verdict (Announced)

- **Tier: T0 (Transparent, patch-safe).**
  - **Surfaces touched:** One new additive read-only HTTP route `GET /s/<reply-id>/board/overview-agents` (`agents-plugin-tool/internal/wsdashboard/page_routes.go:308-371`) returning JSON, additive `omitempty` fields on `wsdashboard.AgentRecordSnapshot` (`agents-plugin-tool/internal/wsdashboard/agent_sessions.go:205-232`, ignored by older `/meta/*` JSON readers), plus frontend Overview assets (`agents-plugin-tool/frontend/src/overview-agents.ts`, `agents-plugin-tool/internal/wsdashboard/assets/overview.js`, `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview-agents.css`) and i18n table entries (`agents-plugin-tool/internal/wsi18n/tables/*.json`).
  - **Old binary / old client compatibility:**
    - Pre-change dashboard pages (`agents-plugin-tool/internal/wsdashboard/assets/overview.js`) never request `/board/overview-agents`, so old browsers against a new daemon behave identically.
    - New dashboard pages degrade cleanly on `404` / unavailable responses or missing optional JSON keys by rendering standard Overview cards with zero console errors or Quick Look regressions.
    - No on-disk store format, `<wb:relate>` XML grammar, `EntrySystem` / `AgentEvent` schema (`agents-plugin-tool/internal/wswhiteboard/agent_relations.go:53-128`), `BoardAgentStamp` hash (`agents-plugin-tool/internal/mcp/dashboard_agent_relations.go:103-107`), `/mcp` hello, or config manifest field is altered.
    - No migration or minor version bump is required.

### Zero-I/O & Zero-Subprocess Telemetry Contract (Technical)

- **Dedicated read-only JSON endpoint `GET /s/<reply-id>/board/overview-agents` over embedding telemetry in `#r-board` HTML:**
  - `DashboardSessionSource.BoardAgentStamp` (`agents-plugin-tool/internal/mcp/dashboard_agent_relations.go:103-107`) intentionally hashes only badge status/identity fields so token counts, activity captions, and timestamps never churn `#r-board` DOM swaps. Keeping `#r-board` HTML and `BoardAgentStamp` unchanged preserves zero overhead while Overview is closed.
  - Serve `GET /s/<reply-id>/board/overview-agents` under the session page's read-only access rule with ETag revalidation (`serveRevalidatedJSON`, matching `handleBoardTopics` in `agents-plugin-tool/internal/wsdashboard/board_topics_route.go:18-47`).
  - *Rejected:* Injecting rich telemetry JSON into `#r-board` HTML attributes (would either churn `#r-board` on every live token tick or serve stale telemetry).
- **Strict 0 File I/O, 0 SQLite Queries, 0 `git` Subprocesses, and 0 OS Process-Table Scans on Overview Open:**
  - **Topic-to-agent relations:** Add a read-only `TopicAgentRelations() map[string][]TopicAgentLink` accessor on `wswhiteboard.BoardDB` (`agents-plugin-tool/internal/wswhiteboard/agent_relations.go:187-269`) that snapshots `{ReplyID, Role}` per topic directly from the resident `agentRelationIndex` under `b.mu.Lock()`. Expose it through the existing `wsdashboard` interface seam (`boardAgentSource` / an optional `boardTopicAgentSource` forwarded by `agentSessions` in `agents-plugin-tool/internal/wsdashboard/page_agent_relations.go:7-23`, implemented by `mcp.DashboardSessionSource.BoardTopicAgents` reading an already-resident `whiteboardSlot` from `src.store.boards.slots` without opening SQLite or reading disk; if no slot is resident yet for a session without an open board, return an empty topic map rather than reading disk per card). This preserves Go package dependency direction (`internal/wsdashboard` never imports `internal/mcp` or `internal/wsagent`).
  - **Live & ended agent telemetry:** Read exclusively from resident memory:
    - Owner's `d.snapshots.lastKnown(d.dir, ownerReplyID)` (memory-only for a non-nil cache; guard the nil-cache read-through fallback: agents-plugin-tool/internal/wsdashboard/snapshot_cache.go#L130-L151) (`wslive.Snapshot.Agents`) and each related agent's own `d.snapshots.lastKnown(d.dir, agentReplyID)` (`wslive.Snapshot.Lead`, `Usage.Context`, `Repo`, `Agents`),
    - Resident `wsdashboard.AgentMetadataHost.AgentRecord(id)` (`agents-plugin-tool/internal/wsdashboard/agent_sessions.go:205-232`, implemented in memory by `(*wsagent.Runner).AgentRecord` at `agents-plugin-tool/internal/wsagent/runner_meta.go:199-236`), extending `AgentRecordSnapshot` with optional additive `omitempty` fields (`Cwd`, `CreatedAt`, `LastActiveAt`, `ActiveMs`, `LastTurn`, `UnreadMail`, `PendingReports`) populated from `rec` in RAM (still T0: `AgentRecordSnapshot` additions are `omitempty` JSON fields ignored by old clients),
    - Nested active children are projected directly from the same in-memory `snap.Agents` / `AgentRecordSnapshot.Parent` graph (preserving depth-1 child strips under their parent ribbon).
  - **Worktree / branch / dirty / commit counts (0 `git` subprocess spawns):**
    1. Prefer the agent's own `lastKnown` `wslive.Snapshot.Repo` (`Folder`, `Branch`, `Ahead`, `Behind`, `Modified`, `Staged`, `Untracked`),
    2. Else read `d.git.badge(rec.Root)` (`agents-plugin-tool/internal/wsdashboard/gitbadge.go:440-451`, a pure mutex + map read) **only when `b != nil && b.State == gitOK`**. Never call `gitWatcher.watch`, `refresh`, or `readGitBadge` from Overview open,
    3. Else derive worktree folder purely from string `filepath.Base(rec.Root)` / `filepath.Base(rec.Cwd)` and omit uncached branch / modified / ahead counts cleanly.
    - Note: `Ahead` represents upstream-ahead commits (`wslive.Repo.Ahead` / `GitBadge.Ahead`); display `↑N` only when `Ahead > 0` and modified count (`Modified + Staged + Untracked`) only when cached (`gitOK` or snapshot `Repo.Branch != ""`).
  - **RAM / RSS handling (0 OS process-table scans):**
    - `GET /holders/metrics` (`agents-plugin-tool/internal/wsdashboard/holders_metrics.go:1-60`) samples `wsproctree` strictly on demand while the Holders popup is open (`localViewer` only) and discards stale samples on the next sampling request after more than 30s idle; prior samples can remain resident until that request (agents-plugin-tool/internal/wsdashboard/holders_metrics.go#L84-L99).
    - Therefore, Overview open MUST NOT trigger `wsproctree` or process-table scanning. Omit the mockup's RAM metric by default on 0-IO Overview open (displaying real 0-IO daemon telemetry: worktree, branch, cached dirty/ahead, context ring, compactions, exec/mail counts). If a local session already has a fresh in-memory `holderTrace` sample cached for `rec.HolderID`, an optional `rssBytes` field may be read passively from memory without sampling; when absent or `0`, omit the RAM slot cleanly.
    - *Rejected:* Sampling `wsproctree` on `/board/overview-agents` (violates `ai-docs/manuals/performance.md` interactive zero-scan rule and introduces OS process-table latency on Overview open).
- **Live refresh cadence while Overview is open:**
  - Fetch `GET /s/<reply-id>/board/overview-agents` immediately when Overview opens, and re-fetch (ETag-revalidated, coalesced at most once per ~1s and skipped while `document.hidden`) when `tree`, `board`, or `rail` SSE region swaps land while Overview remains open. Cancel in-flight fetches on Overview close or session swap (`AbortController` / generation token).

### Frontend Architecture, CSS Ownership, and Interactions (Technical)

- **TypeScript module + thin `overview.js` integration (`ai-docs/manuals/frontend-typescript.md`):**
  - `agents-plugin-tool/internal/wsdashboard/assets/overview.js` is already `43,206` bytes. Author all new Overview related-agent pure logic and DOM rendering in `agents-plugin-tool/frontend/src/overview-agents.ts` with unit tests in `agents-plugin-tool/frontend/src/overview-agents.test.ts`.
  - Compile `overview-agents.ts` as an IIFE classic bundle `overview-agents-classic.mjs` in `agents-plugin-tool/frontend/build.mjs` (registered in `pruneStale`, `classicOptions`, and `inlined` guard alongside `voice-chunker-classic.mjs` and `macos-word-nav-classic.mjs`), exposing `window.WsOverviewAgents`. Load it in `agents-plugin-tool/internal/wsdashboard/pages.go` alongside `OverviewScript`, treating a missing generated build as empty so checkouts without `npm run build` still compile and degrade gracefully to standard Overview.
  - Keep edits to `overview.js` minimal: left-gutter width calculation (`--ov-gutter`), `.d-ov-panel-bg` + `.d-ov-row` 2-track grid wrapper, `classify()` empty-gutter click-through, `Escape` delegation to close Quick Inspector before Overview, and lifecycle hooks (`open`/`refresh`/`resize`/`close`/`reset`) invoking `window.WsOverviewAgents` when present.
- **Dedicated stylesheet & `d-ov-` class namespace (`css_collision_test.go`):**
  - Add `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview-agents.css` and register it right after `dashboard-overview.css` in `dashboardStyleFiles` (`agents-plugin-tool/internal/wsdashboard/pages.go:270`; automatically matched by `//go:embed assets/dashboard-*.css` at line 29).
  - Prefix every new class with `d-ov-` (matching the `dashboard` module prefix `d` checked by `agents-plugin-tool/internal/wsdashboard/css_collision_test.go:26`) — e.g. `.d-ov-panel-bg`, `.d-ov-row`, `.d-ov-agents-slot`, `.d-ov-agents-wrap`, `.d-ov-ribbon`, `.d-ov-child-strip`, `.d-ov-ctx-ring`, `.d-ov-ended-strip`, `.d-ov-ended-summary`, `.d-ov-ended-chips`, `.d-ov-echip`, `.d-ov-echip-expand`, `.d-ov-ended-more`, `.d-ov-card-agents`, `.d-ov-agent-pop` — avoiding any bare class collision with `whiteboard`, `tracker`, or `memo`.
- **Two-track geometry, empty gutter click-through, and 1-column fallback:**
  - Wide layout (`availableLeft >= 320px`, measured between `#rail` right edge / viewport left margin and `--ov-left`, excluding 1-column / narrow viewports): set `--ov-gutter` clamped up to `min(availableLeft - 16, 810)px` (room for up to `790px` ribbon + `20px` gap), expand `.d-ov-panel` leftward (`left: calc(var(--ov-left) - var(--ov-gutter)); width: calc(var(--ov-width) + var(--ov-gutter));`), move the translucent backdrop onto `.d-ov-panel-bg` (`right: 0; width: var(--ov-width); pointer-events: none;`), and lay out each `.d-ov-row` as `grid-template-columns: var(--ov-gutter) minmax(0, 1fr)`.
  - Preserve mouse-wheel scrolling over the full `.d-ov-scroll` area while treating clicks in empty `.d-ov-panel` / `.d-ov-scroll` / `.d-ov-list` / `.d-ov-row` / `.d-ov-agents-slot` / `.d-ov-agents-wrap` space outside `.d-ov-card` and interactive agent controls as `"outside"` in `overview.js` `classify()`, closing Overview cleanly.
  - Narrow / 1-column fallback (`availableLeft < 320px` or 1-column viewport): set `--ov-gutter: 0px` and `data-ov-gutter="inline"` on `.d-ov-panel`, hide `.d-ov-agents-slot`, and render compact active + ended summary/chips inline in `.d-ov-card-agents` inside `.d-ov-card`.
- **V4-B Fixed-Height 28px Ended Strip & Zero Layout Jitter:**
  - `.d-ov-ended-strip` locks `height: 28px; min-height: 28px; max-height: 28px; flex-wrap: nowrap; overflow: hidden;` and `.d-ov-ended-chips` locks `height: 26px; border-radius: 999px;`.
  - `fitEndedRow()` in `overview-agents.ts` computes how many `21px` `.d-ov-echip` pills fit in one row after reserving `hoverHeadroom` (`132px`) and optional `+N` pill width, hiding excess pills behind `.d-ov-ended-more` so expanding any pill's `.d-ov-echip-expand` (`max-width: 0 -> 130px`) on hover/focus never wraps or reflows neighboring Overview rows.
  - Re-run `fitEndedRow()` only on data change or observed container width change (`ResizeObserver` coalesced to one frame), never on hover or scroll ticks.
- **Unified Quick Inspector & Safe Control Reuse:**
  - Mount `.d-ov-agent-pop` as a fixed body portal at `z-index: var(--z-popovers, 60)` (above `--z-overview: 50`, below modals `70`).
  - Session jump invokes existing `go("/s/" + encodeURIComponent(replyId))` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-shell-host.js:168`, passed via `WsOverview.mount` hooks, with `window.location.href` fallback) and closes Overview.
  - Topic jump invokes `WsOverview.pick(topicEl)` and closes Quick Inspector + Overview.
  - Live agent controls appear **only** when the agent is active AND `root.hasAttribute("data-can-control")`: Interrupt posts to existing `POST /s/<replyId>/interrupt` (`agents-plugin-tool/internal/wsdashboard/page_routes.go:60`); Close delegates to existing `subagentClose` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-lead-permissions.js:80-105`) so confirmation semantics stay identical to the HUD.
- **GPU Hygiene & Reduced Motion:**
  - Zero continuous `requestAnimationFrame` loops when idle. Elapsed counters update at most once per 1s/5s interval only while Overview is open and `!document.hidden`, with timer teardown on close/reset.
  - `@media (prefers-reduced-motion: reduce)` and `:root[data-animation-paused]` disable live status-dot pulse animations and width/opacity transitions.
- **i18n Coverage (11 Locales):**
  - Reuse existing Session Rail / HUD status keys (`rail.act.*`, `js.hud.state.*`, `js.hud.compactions`, `js.hud.compactorigin.*`) wherever semantics match so Session Rail and Overview tone stay identical.
  - Add all new Overview related-agent keys (`js.overview.agents.*`) across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- **Authoritative Visual & Interaction Reference:** `ai-docs/assets/mockups/261205/overview-side-agents-v4/index.html` (**Variant V4-B**, with `styles.css`, `app.js`, and `mock-api.js`). Implementation verification MUST capture live screenshots and compare them side by side against Variant V4-B in both dark and light themes.
- **Zero-I/O & Zero-Subprocess Invariant:** `GET /s/<reply-id>/board/overview-agents` MUST perform 0 filesystem reads, 0 SQLite queries per card, 0 `git` subprocess spawns, and 0 OS process-table scans on Overview open.
- **Preserve Existing Translucent Overview & Quick Look Invariants (`261203`):** `#bcol`, `#bcol.scrollTop`, `BoardViewport` (`READY(free)`), 4-column Quick Look live card reparenting + height-locked placeholder, and all assertions in `agents-plugin-tool/internal/wsdashboard/testdata/overview-translucent-overlay.browser.cjs` must remain intact.
- **CSS & File-Size Hygiene:** All new dashboard CSS classes MUST pass `TestCSSClassesDoNotCollideAcrossModules` (`agents-plugin-tool/internal/wsdashboard/css_collision_test.go`) using the `d-ov-` prefix; keep new frontend logic in `frontend/src/overview-agents.ts` and `dashboard-overview-agents.css` rather than growing `overview.js` unnecessarily.
- **No Unrelated Work / Scope Boundaries:** Do not implement a standalone full-page agent map (`(2309)=a`), do not modify `<wb:relate>` persistence or `BoardAgentStamp`, and do not trigger background `wsproctree` polling.

## Prior Decisions

- 03fd4f982 (2026-12-05, commit): "T0 compatibility: zero new snapshot, ring, wire, or SQLite fields; server-side projection uses strictly in-memory snapshot agents, contacts, and lookup.get with zero extra lookup.snap disk reads." — bearing: supports
- 09e2a98b1 (2026-12-05, commit): "Lands Sub Lead's standalone interactive HTML mockup ai-docs/assets/mockups/261205/overview-side-agents-v3/{index.html,styles.css,app.js,mock-api.js}" — bearing: supports
- b9834af42 (2026-12-01, commit): "ClosedAt and HandedOffAt from RecordByReplyID are the memory-only closure evidence; Lineage status is not." — bearing: constrains
- 272b6c9d9 (2026-12-01, commit): "Badge resolution accepts the hosted row prefix persisted by older daemons." — bearing: constrains
- dc0e6ea11 (2026-12-01, commit): "Store relation authority in immutable system-entry metadata (storage type 4, later migrated to daemon-cache SQLite authority while keeping immutable type-4 relation metadata intact), so old topic UPSERTs cannot strip it." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 spans wswhiteboard, mcp, wsdashboard and wsi18n; Phase 2 spans frontend and dashboard assets. |
| scope.surface | cross-module | BoardDB accessor and DashboardSessionSource lookup connect board authority to a new HTTP route. |
| scope.new_public_symbol | yes | Proposed TopicAgentLink, BoardDB.TopicAgentRelations, DashboardSessionSource.BoardTopicAgents and window.WsOverviewAgents. |
| scope.new_type_contract | yes | Proposed TopicAgentLink and overviewAgentsResponse with nested JSON telemetry types. |
| scope.test_surface | new-files | Planned overview_agents_route_test.go, overview_related_agents_browser_test.go, overview-related-agents.browser.cjs and overview-agents.test.ts. |
| complexity.reuse_points | confirmed | Inspected agentRelationsLocked, BoardAgentStamp, gitWatcher.badge, SnapshotCache.lastKnown, readWithWordNav and existing Overview integration. |
| complexity.side_effect_risk | high | Resident-board locking and interactive route must preserve zero filesystem access, subprocess work and board cache churn. |
| risk.correctness | high | Lifecycle classification, nullable snapshot evidence, relation locking and ETag freshness cross modules. |
| risk.fit | high | Shared scrolling, 28px geometry, narrow fallback and live card reparenting must preserve existing Overview invariants. |
| risk.test | high | Endpoint instrumentation and browser hover, focus, geometry and theme assertions need meaningful fixtures. |
| risk.security_or_contract | moderate | New telemetry route and inspector controls must retain existing session access and control checks. |

## Phases

### Phase 1: Zero-I/O Telemetry Projection Endpoint, Resident Relation Accessor, and 11-Locale i18n

#### Goal
Expose a memory-only, ETag-revalidated `GET /s/<reply-id>/board/overview-agents` JSON endpoint backed exclusively by resident daemon state (`BoardDB.agentRelationsLocked`, `wslive.Snapshot`, `wsagent.Record`, and already-cached `gitWatcher` badges), plus complete 11-locale i18n keys and Go unit tests proving zero I/O / zero subprocess spawns.

#### Files to Modify / Create
- `agents-plugin-tool/internal/wswhiteboard/agent_relations.go` — add `TopicAgentLink` struct (`ReplyID`, `Role`) and read-only `(b *BoardDB) TopicAgentRelations() map[string][]TopicAgentLink` reading solely from `b.agentRelationsLocked()` in deterministic sorted order.
- `agents-plugin-tool/internal/wsdashboard/page_agent_relations.go`, `agents-plugin-tool/internal/mcp/dashboard_agent_relations.go` & `agents-plugin-tool/internal/mcp/whiteboard_registry.go` — expose a memory-only `BoardTopicAgents(owner string) map[string][]wswhiteboard.TopicAgentLink` method across the `wsdashboard` `boardAgentSource` / `agentSessions` seam (`page_agent_relations.go:7-23`), implemented by `mcp.DashboardSessionSource` inspecting only an already-resident `whiteboardSlot` in `src.store.boards.slots[dir]` (zero SQLite open / zero disk reads; returns nil/empty when no board is resident).
- `agents-plugin-tool/internal/wsdashboard/agent_sessions.go` & `agents-plugin-tool/internal/wsagent/runner_meta.go` — extend `wsdashboard.AgentRecordSnapshot` (`agent_sessions.go:205-232`) with additive `omitempty` fields (`Cwd`, `CreatedAt`, `LastActiveAt`, `ActiveMs`, `LastTurn`, `UnreadMail`, `PendingReports`) and populate them from in-memory `rec` in `(*wsagent.Runner).AgentRecord` (`runner_meta.go:199-236`) so `wsdashboard` reads all record telemetry strictly through `AgentMetadataHost` without importing `wsagent`.
- `agents-plugin-tool/internal/wsdashboard/overview_agents_route.go` (new) — define additive JSON response types (`overviewAgentsResponse`, `overviewTopicAgents`, `overviewAgentItem`, `overviewAgentChild`) and `(d *Daemon) handleOverviewAgents(w, r, replyID)`:
  - Validate `GET`/`HEAD` and `ValidReplyID(replyID)` under the session page's read-only access rule; return `404` for unknown sessions and `serveRevalidatedJSON` (ETag + `304`) for valid sessions.
  - Project each topic's active and ended/closed related agents strictly from RAM:
    - Live status/phase/holding/holdingShell/alive/caption/active tool preview/contextTokens/contextWindow/contextSoft/contextLevel/compacting/compactions/compactOrigin/done/failed/outputTps/activeMs/turnStartedAt/startedAt/endedAt/backgroundTasks from non-nil `d.snapshots.lastKnown(d.dir, owner)` and `d.snapshots.lastKnown(d.dir, agentReplyID)` (guard `d.snapshots != nil` so `SnapshotCache.lastKnown` at `snapshot_cache.go#L130-L151` never falls through to disk read-through; match snapshot rows by `a.ReplyID == id || a.ID == "pi:"+id` per `dashboard_agent_relations.go:62`),
    - Record metadata (`Label`, `Backend`, `Tier`, `Model`, `Effort`, `Root`, `Cwd`, `Parent`, `CreatedAt`, `LastActiveAt`, `ClosedAt`, `HandedOffAt`, `ActiveMs`, `LastTurn`, `UnreadMail`, `PendingReports`, `HolderID`) from `AgentMetadataHost.AgentRecord(id)` (`d.agents`),
    - Nested active children attached under their parent active agent from the same in-memory snapshot/record graph,
    - Worktree/branch/dirty/ahead read ONLY from `snap.Repo` or already-cached `d.git.badge(root)` with `State == gitOK` (never calling `watch`, `refresh`, or `readGitBadge`), falling back to `filepath.Base(root)` with uncached counts omitted,
    - `rssBytes` omitted (`0`, `omitempty`) unless passively present in an already-fresh local `holderTrace` sample without invoking `wsproctree`.
  - Classify active (`running`, or live `done` with `Holding || Alive` and not closed/handed off) vs ended (`closed`, `failed`, or non-alive `done`), sorting active by recency/status and ended newest-first.
- `agents-plugin-tool/internal/wsdashboard/page_routes.go` — register `case sub == "board/overview-agents": d.handleOverviewAgents(w, r, replyID)` in `handleSessionRoutes`.
- `agents-plugin-tool/internal/wsi18n/tables/{de,en,es,fr,it,ja,ko,pt-BR,ru,zh-Hans,zh-Hant}.json` — add all new `js.overview.agents.*` labels, tooltips, aria labels, and Quick Inspector strings across all 11 locale files.
- `agents-plugin-tool/internal/wswhiteboard/agent_relations_test.go`, `agents-plugin-tool/internal/mcp/dashboard_agent_relations_test.go`, `agents-plugin-tool/internal/wsdashboard/overview_agents_route_test.go` (new) — unit tests for `TopicAgentRelations`, resident lookup, active/child/ended projection, ETag `304`, `404` unknown session, **zero git subprocess / zero disk read / zero `wsproctree` invocation**, `BoardAgentStamp` invariance, and `wsi18n` 11-locale parity.

#### Verification
1. `cd agents-plugin-tool && go test ./internal/wswhiteboard/... ./internal/mcp/... ./internal/wsdashboard/... ./internal/wsi18n/... -run 'Test.*(AgentRelation|OverviewAgents|BoardAgent|I18n|Locale)'` passes.
2. Assert in unit test that `handleOverviewAgents` performs 0 `git` command executions and 0 `readGitBadge` / `wsproctree` calls even when related agents point to uncached worktrees or `gitPending` roots.

### Result (73b4070e7) - 2026-12-05

- **Landed:** `5f8769818` (resident `TopicAgentLink` / `BoardDB.TopicAgentRelations`, `WhiteboardStores.peekHeldByReplyID` + `DashboardSessionSource.BoardTopicAgents`, `wsdashboard.BoardTopicAgentSource` seam, additive `omitempty` fields on `AgentRecordSnapshot` populated in memory by `wsagent.Runner.AgentRecord`, passive `holderTrace.cachedRSS`, ETag-revalidated `GET/HEAD /s/<reply-id>/board/overview-agents` in `overview_agents_route.go` + `page_routes.go`, and unit tests across `wswhiteboard`, `mcp`, `wsdashboard`, and `wsagent`) and `73b4070e7` (45 `js.overview.agents.*` entries across all 11 `wsi18n` locale tables).
- **Deviations / Decisions:** Extended `wsagent/runner_meta_test.go` to cover the additive `AgentRecordSnapshot` fields and added `BoardTopicAgentSource` as an optional interface on `wsdashboard` so `BoardAgentStamp` / `BoardAgents` remain untouched (T0 compatible).
- **Verification:**
  - `go test -count=1 ./internal/wswhiteboard/... ./internal/mcp/... ./internal/wsdashboard/... ./internal/wsagent/... -run 'Test.*(AgentRelation|OverviewAgents|BoardAgent|AgentRecord)'`: PASS (`wswhiteboard` 0.695s, `mcp` 1.284s, `wsdashboard` 3.716s, `wsagent` 2.287s), including 0 file-I/O, 0 `git` subprocess, 0 `readGitBadge`, 0 `wsproctree`, ETag `304`, `404`, and `BoardAgentStamp` invariance assertions.
  - `go test -count=1 ./internal/wsi18n`: PASS (6.462s, 11-locale parity & placeholders).
  - `go test -count=1 -short ./internal/wstestutil`: PASS (3.058s, zero `time.Sleep`).
  - `GOOS=windows go vet ./...`: PASS.

### Phase 2: Overview Left-Gutter A1 Ribbons, V4-B 28px Ended Strip, 1-Column Fallback, Quick Inspector, and Browser + Visual Verification

#### Goal
Implement the complete V4-B Overview related-agents experience in TypeScript + dedicated CSS + thin `overview.js` / `dashboard-board-mount.js` wiring, preserving every existing translucent overlay & Quick Look invariant and verifying visually side by side against `ai-docs/assets/mockups/261205/overview-side-agents-v4/index.html`.

#### Files to Modify / Create
- `agents-plugin-tool/frontend/src/overview-agents.ts` (new) — pure telemetry helpers and UI controller exported on `window.WsOverviewAgents`:
  - Pure exported functions (unit-tested in Node): status/phase normalization matching Session Rail tone, context ring geometry + warm (`>=65%`) / hot (`>=85%`) classification, compaction & elapsed formatting, 0-IO omitted-field formatting (no placeholder git/RAM noise), and `fitEndedRow()` deterministic single-row V4-B pill count + `hoverHeadroom` (`132px`) + `+N` overflow computation.
  - DOM renderers & lifecycle controller:
    - A1 refined calm wide telemetry ribbons (`.d-ov-ribbon`, 3-row layout + `16px` SVG context ring + compaction count + quiet exec/mail badges + indented `.d-ov-ribbon-children` / `.d-ov-child-strip`),
    - V4-B fixed `28px` single-row ended-session strip (`.d-ov-ended-strip`: clickable `.d-ov-ended-summary` breadth button + `26px` `.d-ov-ended-chips` capsule tray + `21px` `.d-ov-echip` pills with inline `.d-ov-echip-expand` hover/focus expansion + `.d-ov-ended-more` `+N` button),
    - Narrow / 1-column inline fallback renderer inside `.d-ov-card-agents`,
    - Unified Quick Inspector body-portal popover (`.d-ov-agent-pop`: Detail View with jump to `/s/<replyId>`, jump to topic, gated interrupt/close for live agents; Ended Overflow List View with back-navigation and drill-down; viewport clamping; `Escape` handling returning focus to opener),
    - Coalesced ETag fetch lifecycle (`/s/<rid>/board/overview-agents`) with `AbortController`, visibility-aware coarse elapsed-time ticker (zero idle `rAF` loop), and clean `ResizeObserver` refit for V4-B pills.
- `agents-plugin-tool/frontend/src/overview-agents.test.ts` (new) — `node:test` unit suite for all pure formatting, context ring threshold, status normalization, and V4-B single-row fit + hover headroom + `+N` overflow edge cases.
- `agents-plugin-tool/frontend/build.mjs` — add `overview-agents-classic` IIFE build target, register `overview-agents-classic.mjs` in `pruneStale` and `inlined` guard.
- `agents-plugin-tool/internal/wsdashboard/pages.go` — load optional `overview-agents-classic.mjs` ahead of `overview.js` (missing build treated as empty, matching `readWithWordNav` at agents-plugin-tool/internal/wsdashboard/pages.go#L621-L630) and add `"dashboard-overview-agents.css"` right after `"dashboard-overview.css"` in `dashboardStyleFiles`.
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview-agents.css` (new) — all `d-ov-`-prefixed styles for `.d-ov-panel-bg`, `.d-ov-row` 2-track grid, `.d-ov-agents-slot`, A1 `.d-ov-ribbon` / `.d-ov-child-strip` / `.d-ov-ctx-ring`, V4-B fixed `28px` `.d-ov-ended-strip` / `.d-ov-ended-chips` / `.d-ov-echip` / `.d-ov-echip-expand` / `.d-ov-ended-more`, 1-col `.d-ov-card-agents`, `.d-ov-agent-pop` Quick Inspector, dark/light theme tokens (`light-dark()`, `--wb-*`), and `@media (prefers-reduced-motion: reduce)` + `:root[data-animation-paused]` rules.
- `agents-plugin-tool/internal/wsdashboard/assets/overview.js` & `agents-plugin-tool/internal/wsdashboard/assets/dashboard-board-mount.js` — thin integration:
  - Pass `openSession: go`, `canControl`, `interruptAgent`, `closeAgent: subagentClose` hooks into `WsOverview.mount(...)`,
  - Compute `--ov-gutter` and `data-ov-gutter="side" | "inline"` in `positionOverlay()`, render `.d-ov-panel-bg` and `.d-ov-row` wrappers around `.d-ov-card` + `.d-ov-agents-slot`,
  - Update `classify()` so clicks on empty left-gutter space close Overview while clicks inside `.d-ov-ribbon` / `.d-ov-child-strip` / `.d-ov-ended-strip` / `.d-ov-agent-pop` stay interactive,
  - Delegate `Escape` to close `.d-ov-agent-pop` first before closing Overview, and invoke `WsOverviewAgents` on `enter`, `refresh`, `syncPreview`, `exit`, `reset`, and `tree`/`rail` SSE updates while open.
- `agents-plugin-tool/internal/wsdashboard/testdata/overview-related-agents.browser.cjs` (new) & `agents-plugin-tool/internal/wsdashboard/overview_related_agents_browser_test.go` (new) — Playwright/Chromium browser test suite verifying:
  1. 2/3/4-column left gutter alignment (`--ov-gutter > 0`), single-container zero-frame scroll lock between left gutter and `.d-ov-card`, and empty left-gutter click-to-close,
  2. 1-column / narrow fallback (`--ov-gutter: 0px`, `data-ov-gutter="inline"`, `.d-ov-card-agents` visible inside card, `.d-ov-agents-slot` hidden),
  3. A1 wide telemetry ribbon rendering (status dot + Session Rail-tone label, 16px SVG context ring + warm/hot thresholds + compaction badge, low-saturation worktree/branch/cached git counts, omitted uncached fields, indented nested child strip),
  4. V4-B ended-session strip invariant: `Math.round(strip.getBoundingClientRect().height) === 28` BEFORE hover, DURING hover expansion of `.d-ov-echip`, and across neighboring rows (0px vertical shift / 0px row jitter), plus `+N` overflow pill and summary breadth count,
  5. Unified Quick Inspector: clicking active ribbon / child / ended pill opens Detail View with `/s/<replyId>` jump and topic jump; clicking summary or `+N` opens Ended Overflow List View with drill-down + Back; `Escape` closes popover first then Overview; live interrupt/close controls appear only with `data-can-control`,
  6. Reduced motion (`prefers-reduced-motion: reduce` and `:root[data-animation-paused]`) and dark/light theme parity,
  7. Existing `overview-translucent-overlay.browser.cjs` passes without modification.

#### Verification
1. `cd agents-plugin-tool/frontend && npm run verify && npm run build` passes with zero TypeScript or unit test errors.
2. `cd agents-plugin-tool && go test ./internal/wsdashboard/... -run 'Test(CSSClassesDoNotCollide|Overview|OverviewRelatedAgents)'` passes (including `css_collision_test.go`, `overview_test.go`, `overview-translucent-overlay.browser.cjs`, and `overview-related-agents.browser.cjs`).
3. Capture live Chromium screenshots of the implemented Overview (wide desktop dark & light themes + hover-expanded V4-B pill + Quick Inspector + 1-column narrow fallback) and compare side by side against `ai-docs/assets/mockups/261205/overview-side-agents-v4/index.html` (Variant V4-B) to confirm visual, tonal, spacing, and 28px single-row fidelity.

### Result (5dfcafe6f) - 2026-12-05

- **Landed:** `d246cb828` (`frontend/src/overview-agents.ts` + `overview-agents.test.ts`, `frontend/build.mjs` `overview-agents-classic.mjs` target, `dashboard-overview-agents.css` using `d-ov-` classes, thin `overview.js` / `dashboard-board-mount.js` / `dashboard-board.js` / `pages.go` / `frame_assets.go` wiring, `overview_test.go` `.d-ov-row` helper), `07ce454fc` (`overview_related_agents_browser_test.go`, `testdata/overview-related-agents.browser.cjs`, reduced-motion CSS specificity fix), and review-remediation commits `de925e181` & `5dfcafe6f` (non-starving coalesced SSE refresh via `pendingRefresh`, in-place nested button reconciliation + reorder/hide focus preservation, active-only gating for Quick Inspector Interrupt/Close controls, and delayed-SSE / changed-payload focus / ended-control browser regressions).
- **Deviations / Decisions:**
  - Passed `closeAgent` as a lazy closure in `dashboard-board-mount.js` (matching `openSession`) so unmodified `overview-translucent-overlay.browser.cjs` passes without loading `dashboard-lead-permissions.js`.
  - Kept left-gutter sizing compatible with `data-stage-fill` both ON and OFF so the branch anchored on `7646653ce` integrates cleanly with `develop`'s stage-fill default change.
  - Shipped depth-1 child chips as compact single-line rows matching the backend `overviewAgentChild` contract.
- **Review:** Independent read-only `code-review-lite:medium` Round 1 (`3b47494e-01-findings.md`) flagged 3 Important frontend findings; all 3 were fixed in `de925e181` + `5dfcafe6f` and verified **clean** (`Remaining: none`) in Round 2 (`4a117c1d-01-findings.md`).
- **Verification:**
  - `WS_PLAYWRIGHT_MODULE=... npm run verify && npm run build`: PASS (865/865 tests, 0 failures, 0 skipped; 29 bundles built; only `assets/generated/PLACEHOLDER` tracked).
  - `WS_PLAYWRIGHT_MODULE=... go test -count=1 -v ./internal/wsdashboard/... -run 'Test(OverviewRelatedAgentsBrowser|BoardOverviewTranslucentOverlayBrowser|CSSClassesDoNotCollide|Overview)'`: PASS (21.327s; `TestOverviewRelatedAgentsBrowser` 8/8 PASS; unmodified `TestBoardOverviewTranslucentOverlayBrowser` 9/9 PASS; `TestCSSClassesDoNotCollideAcrossModules` PASS).
  - Visual comparison: compared `scratch/visual-parity/{live-wide-dark,live-wide-light,live-hover-v4b,live-inspector-detail,live-inspector-ended,live-inline-1col}.png` vs `ai-docs/assets/mockups/261205/overview-side-agents-v4/index.html` (`ref-v4b-dark.png`, `ref-v4b-light.png`, Variant V4-B): **match**.
  - `git diff --check 7646653ce..HEAD`: clean (LF-only, 0 new 0B `ai-docs/.plans/` files).


## Resolution (2026-12-05)

Implemented Phases 1 and 2 on impl/develop/gizmo-amuck-dial (5f8769818..5dfcafe6f): zero-I/O GET/HEAD /s/<reply-id>/board/overview-agents endpoint, 11-locale wsi18n keys, A1 wide telemetry ribbons, V4-B fixed 28px single-row ended strip with inline hover expansion and +N overflow, 1-column inline fallback, unified Quick Inspector with active-only gated controls, Chromium browser tests, V4-B dark/light visual parity match, and clean Round 2 independent code-review-lite verification.
