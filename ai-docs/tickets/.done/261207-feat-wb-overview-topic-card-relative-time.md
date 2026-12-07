---
title: "한 눈에 보기(Overview) 토픽 카드 우상단 마지막 활동 상대 시간 표시"
completed: 2026-12-07
---

# Display Last-Activity Relative Timestamp on Overview Topic Cards

## Background

Regular whiteboard topic cards already display each topic's last-activity relative timestamp in the top-right header (`time.tago[data-at]` in `agents-plugin-tool/internal/wswhiteboard/assets/page.tmpl:6,39`, populated via `stampUpdatedFacts` in `agents-plugin-tool/internal/wswhiteboard/view.go:225-227,916-951`). The whiteboard Overview ("한 눈에 보기") panel (`agents-plugin-tool/internal/wsdashboard/assets/overview.js`) currently renders only the topic title (`.d-ov-title`) and badges (`.d-ov-badges`) inside `.d-ov-head`.

Overview reads directly from live `section.topic[data-topic]` DOM nodes in `#bcol`, where `:scope > .tophead > .tbar > time.tago[data-at]` is already present with `datetime`, `data-at` (Unix ms), `title`, and fallback `HH:MM` text (`overview.js:40-52,491-501`). Furthermore, the live ticker (`agents-plugin-tool/internal/wswhiteboard/assets/ago.js:154-159,242-256`) queries `document.querySelectorAll("time.tago[data-at]")` every 1000 ms (pausing when hidden/paused), and `.d-ov-layer` is appended to `doc.body` (`overview.js:549-560`). Reusing `time.tago[data-at]` in `.d-ov-head` therefore enables automatic live updates with zero Go, API, or `ago.js` changes.

This is a **Track B** trivial 2-file pattern-following UI addition (`todo/` -> lightweight delegate + close citing commit, no Sage review or `ready/` promotion required).

## Decisions

- **Compatibility Tier:** `T0` (pure client-side Overview UI presentation; no Go API, store, MCP tool, or config manifest changes).
- **DOM reuse over new API/ticker:** Copy `data-at`, `datetime`, `title`, and initial formatted text (via `window.wbAgo(card)` / `srcTime.textContent`) from `srcNode.querySelector(":scope > .tophead > .tbar > time.tago[data-at]")` into `<time class="tago d-ov-ago">` rather than adding backend fields or a separate Overview timer.
- **Header ordering:** Place `<time class="tago d-ov-ago">` inside `.d-ov-head` immediately between `.d-ov-title` and `.d-ov-badges`, matching `.tbar` order (`title -> time.tago -> badges`).

## Constraints

- **No CSS `:has()`:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview.css` must NOT use `:has()` (enforced by `agents-plugin-tool/internal/wsdashboard/testdata/overview-preview-shape.test.cjs:452`).
- **Implementation Conventions (`AGENTS.md`):**
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/release-compatibility.md`
- **No redundant DOM writes:** Skip attribute/text mutations in `syncCardEl` / `refresh()` when `data-at` and `datetime` are unchanged.
- **Verification:** Run local focused Node test (`overview-preview-shape.test.cjs`) and `w5090` targeted Go tests (`./internal/wsdashboard/... -run TestOverview`) per repo remote-build policy.

## Phases

### Phase 1: Render and style relative timestamps on Overview topic cards

1. **`agents-plugin-tool/internal/wsdashboard/assets/overview.js`**
   - In card creation (`overview.js:412-420`) and `syncCardEl` / `refresh()` (`overview.js:491-501`), add `<time class="tago d-ov-ago">` inside `.d-ov-head` immediately between `.d-ov-title` and `.d-ov-badges`.
   - Copy `data-at`, `datetime`, `title`, and initial formatted text (via `window.wbAgo(card)` / `srcTime.textContent`) from `srcNode.querySelector(":scope > .tophead > .tbar > time.tago[data-at]")`.
   - Set `hidden = true` (and clear stale attributes if needed) when the source timestamp is absent (e.g., `.bcard` rows or unstamped topics); unhide when present.
   - Guard against redundant DOM attribute writes when `data-at` and `datetime` have not changed.

2. **`agents-plugin-tool/internal/wsdashboard/assets/dashboard-overview.css`**
   - Style `.d-ov-head > .tago` (or `.d-ov-ago`) to match `.tbar .tago` (`page-items.css:75-76`): `flex: none; min-inline-size: 0; font-size: 11.5px; color: var(--wb-muted-fg); white-space: nowrap; font-variant-numeric: tabular-nums;`.
   - Ensure `.d-ov-title` truncates cleanly with ellipsis alongside `.d-ov-badges` on narrow panes in both dark and light themes, without using `:has()`.

3. **Tests (`agents-plugin-tool/internal/wsdashboard/testdata/overview-preview-shape.test.cjs`, and/or `overview_test.go` / `board-hold-header-overview-rail.browser.cjs`)**
   - Verify `.d-ov-head` renders `<time class="tago" data-at="...">` between `.d-ov-title` and `.d-ov-badges`.
   - Verify the timestamp updates when the source timestamp changes and hides properly when absent (e.g., `.bcard`).
   - Verify the zero-`:has()` CSS rule remains intact.


## Resolution (2026-12-07)

Merged into develop (9eca04018d100c21b88f558e8a9b2a366416d983) with Overview topic card relative timestamp mirroring (<time class="tago d-ov-ago">), collision-safe CSS styling, local+w5090 verification, and clean code-review-lite (d7936086-01-findings.md).
