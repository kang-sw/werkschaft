---
title: 세션 레일 미결 카운트에 미보류 ANNOUNCED·TECHNICAL 항목 합산 및 보류 차감 일관화
completed: 2026-12-09
---

# Include unheld ANNOUNCED/TECHNICAL items in session rail open count and align hold subtraction

## Background

The dashboard session rail open-ask badge (`.qbn` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:625`), hover card open-asks metric (`railHover.OpenAsks` in `agents-plugin-tool/internal/wsdashboard/pageview_rail_row.go:294`, rendered in `dashboard.tmpl:632`), and rail attention/new-ask attribute (`data-asks` / `OpenAskIDs` in `dashboard.tmpl:625` and `agents-plugin-tool/internal/wsdashboard/rail_open_asks.go:65-84`) currently count and track only `policy` and `check` items (`State.OpenAskCountExcluding` at `agents-plugin-tool/internal/wswhiteboard/store.go:173-191`, `State.OpenAskIDs` at `store.go:196-212`).

Because `announced` and `technical` (`ack`) items also require owner acknowledgement before a session can proceed, omitting them from the session rail makes sessions with pending `announced`/`technical` items appear clear on the rail.

In addition, `BoardDB.SetHold` (`agents-plugin-tool/internal/wswhiteboard/board_db_holds.go:48-52`) already supports holding `ack` items (`technical` and `announced`), and `pill.js` moves held `.arow` items into `.wb-oq-held`, but `pageDataBase` (`agents-plugin-tool/internal/wswhiteboard/page_data.go:22,34`), `page.tmpl:39` (`len .Acks`), and `syncTopicBars` (`agents-plugin-tool/internal/wswhiteboard/assets/pill.js:374`) fail to subtract held `ack` items.

## Constraints

| paths | manual |
|---|---|
| `agents-plugin-wsflow/`, `agents-plugin-tool/` | `ai-docs/manuals/shipped-surface-boundary.md` |
| `agents-plugin-tool/internal/` | `ai-docs/manuals/release-compatibility.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/performance.md` |
| `agents-plugin-tool/` | `ai-docs/manuals/testing.md` |
| `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/dashboard-style.md` |
| `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/` | `ai-docs/manuals/live-ui-workflow.md` |

- Run Go build/test verification on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run ...` (no local `go test` on Windows V3).

## Decisions

- **(2896)=b — Session rail display ONLY includes unheld `ANNOUNCED` + `TECHNICAL`:**
  - Owner directive: *"어차피 두 항목도 제가 승인해야 넘어가는 건 마찬가지라서요. 세션 레일 표기에서만 해당 숫자 표시되게 하는 게 좋겠습니다."*
  - Rail session row badge `.qbn` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:625`, `agents-plugin-tool/internal/wsdashboard/pageview_rail_row.go:281-282`) displays total unheld open items across all 4 classes (`policy` + `check` + `technical` + `announced`).
  - Rail worktree rollup `.wt-rollup-qbn` (`agents-plugin-tool/internal/wsdashboard/assets/rail.js:984-985,1030-1035`) sums `.qbn .d-qbn-sub`, so it automatically reflects the updated rail total without changing rollup aggregation.
  - Rail hover card open-asks metric (`railHover.OpenAsks` in `pageview_rail_row.go:294`, rendered in `dashboard.tmpl:632`) matches the rail session row badge (includes unheld `announced` + `technical`).
  - Rail new-ask attention highlight (`data-asks` in `dashboard.tmpl:625`, filtered in `agents-plugin-tool/internal/wsdashboard/rail_open_asks.go:65-84`) includes unheld `announced` + `technical` item IDs so new `announced`/`technical` asks trigger the same rail attention indicator.
- **(2897)=a — Preserve inside-board semantics and `CountPolicy` back-compat:**
  - Do **not** change topic-level `?` (`policy` + `check`) vs `!` (`announced` + `technical`) separation inside the whiteboard (`agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:39`, `agents-plugin-tool/internal/wswhiteboard/assets/pill.js:338-400`), `#ack-all` (`page.tmpl:152`), `.wb-topic-hold`, `.wb-topic-close`, or index/companion `CountPolicy` semantics (`agents-plugin-tool/internal/wsdashboard/index.go:29-32,128-129`, `agents-plugin-tool/internal/wsdashboard/companion_live_context.go:98-101`).
  - Keep `CountPolicy` meaning unchanged (`policy` + `check` only); expose an explicit unheld-ack / rail-open helper (e.g., `TopicView.UnheldAckCount()`, `State.OpenAckCountExcluding(held)`, `State.OpenRailAskIDs()`, and `RailRow.CountRailOpen` = `CountPolicy + CountUnheldAcks`) for rail rendering.
- **Hold (`held`) exclusion consistency for `ANNOUNCED` & `TECHNICAL`:**
  - `BoardDB.SetHold` (`agents-plugin-tool/internal/wswhiteboard/board_db_holds.go:48-52`) already persists holds for `ack` items (`technical`/`announced`).
  - Fix both backend (`TopicView.UnheldAckCount()`, `pageDataBase` `CountAcks` / `CountBulk` in `agents-plugin-tool/internal/wswhiteboard/page_data.go:22,34`, `page.tmpl:39` `.chip.ok`) and frontend (`syncTopicBars` in `agents-plugin-tool/internal/wswhiteboard/assets/pill.js:365-406`, line `374`) so holding an `announced`/`technical` item subtracts it from both the session rail badge and the topic `!` / `#ack-all` counts consistently with `policy`/`check`.
- **Compatibility Tier — `T0` (transparent):**
  - Cross-version surfaces: `wsmeta.SessionIndexEntry` (`agents-plugin-tool/internal/wsmeta/session_index.go:10-45`, `agents-plugin-tool/internal/wsdashboard/index_persistence.go:80,125`) and `wsdashboard.SessionData` / `Session` (`agents-plugin-tool/internal/wsdashboard/index.go:26-53,119-143`).
  - `CountPolicy` and `OpenAskIDs` retain their existing `policy` + `check` semantics. Any new rail-ack/rail-open fields or `session_index` columns use additive defaults (`0` / `""`), so older binaries ignore unknown additions and continue reading/writing `count_policy` and `open_ask_ids` normally.

## Phases

### Phase 1: Include unheld ANNOUNCED/TECHNICAL in rail open count and align hold subtraction

Implement the rail open-count inclusion of unheld `announced`/`technical` items and consistent hold subtraction across backend and frontend:

1. **`wswhiteboard` store, view, and page template:**
   - Add `State.OpenAckCountExcluding(held []int) int` and `State.OpenRailAskIDs() string` (or `OpenAckIDs()`) in `agents-plugin-tool/internal/wswhiteboard/store.go` alongside `OpenAskCountExcluding` and `OpenAskIDs`.
   - Add `TopicView.UnheldAckCount() int` in `agents-plugin-tool/internal/wswhiteboard/view.go` (matching `UnheldAskCount()`), and update `pageDataBase` (`agents-plugin-tool/internal/wswhiteboard/page_data.go:22,34`) so `CountAcks` and `CountBulk` sum `t.UnheldAckCount()` rather than `len(t.Acks)`.
   - Update `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:39` so `.chip.ok` renders `$.UnheldAckCount` (and hides when `0`), while keeping `?` vs `!`, `#ack-all`, `.wb-topic-hold`, and `.wb-topic-close` semantics unchanged.
2. **Frontend `pill.js` hold subtraction:**
   - Update `syncTopicBars` in `agents-plugin-tool/internal/wswhiteboard/assets/pill.js:374` so `.arow` items skip `held(el)` when counting `c.ack` (matching `.policy`/`.ckrow` at lines `375-377`), and notify `window.wbRail.refresh()` when rail-visible counts change.
3. **`mcp` sweep and `wsdashboard` rail projection:**
   - Populate unheld ack count and rail open-ask IDs in `DashboardSessionSource.ReadSession` (`agents-plugin-tool/internal/mcp/dashboard_sessions_sweep.go:80-86`) and carry them through `SessionData` / `Session` (`agents-plugin-tool/internal/wsdashboard/index.go`, `wsmeta/session_index.go` if persisted with T0 defaults) without altering `CountPolicy` or `OpenAskIDs`.
   - Update `railOpenAsksComplete` (`agents-plugin-tool/internal/wsdashboard/rail_open_asks.go:65-84`) and `railRow` / `dashboard.tmpl:625,632` (`pageview_rail_row.go:281-282,294`) so `.qbn`, `Hover.OpenAsks`, and `data-asks` reflect total unheld open items (`policy` + `check` + `technical` + `announced`), while `.wt-rollup-qbn` (`rail.js:984-985,1030-1035`) automatically sums `.qbn .d-qbn-sub`.
4. **Tests & Verification:**
   - Go unit/integration tests:
     - `wswhiteboard`: `UnheldAckCount()`, `OpenAckCountExcluding(held)`, `OpenRailAskIDs()`, `pageDataBase` `CountAcks`/`CountBulk` excluding held acks, and `.chip.ok` rendering/hiding in `page.tmpl`.
     - `wsdashboard`: `railOpenAsksComplete` filtering answered/held ack IDs, `RailRow` `.qbn` badge + `Hover.OpenAsks` + `data-asks` including unheld `announced`/`technical` while `CountPolicy` stays `policy`+`check` only, and `.wt-rollup-qbn` reflecting the sum.
     - `mcp`: `DashboardSessionSource.ReadSession` with held/unheld `announced`/`technical` items preserving `CountPolicy` and updating rail open count.
   - Frontend test: verify `syncTopicBars` in `pill.js` excludes `wb-held` `.arow` items from `.chip.ok`.
   - Remote verification on `w5090`:
     `D:/sys_lock.sh remote w5090 parallel-run <who> <min> --sync '<wt>' -- 'export PATH=$HOME/.local/node/bin:$HOME/sdk/go/bin:$PATH; cd agents-plugin-tool && go test ./internal/wswhiteboard/... ./internal/wsdashboard/... ./internal/mcp/... ./internal/wsmeta/...'`


## Resolution (2026-12-09)

Implemented via Discussion lead single-delegation exception and merged into develop at f13cd9171917fb3fec500cf60a057fe5b648efa4 (w5090 -race + Chromium + Node + Windows vet PASS, code-review-lite CLEAN).
