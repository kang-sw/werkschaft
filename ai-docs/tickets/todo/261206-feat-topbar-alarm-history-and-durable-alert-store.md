---
title: "상단 검색창 우측 알람·호출 통합 이력 버튼·팝오버 및 영속 이력 저장소"
related:
  261203-feat-user-alarm-and-call-user: prerequisite — introduced ws/session.call_user alerts, wsalarm SQLite active store, user-alert.ts banners, and alarm-command.ts active popover
---

# 상단 검색창 우측 알람·호출 통합 이력 버튼·팝오버 및 영속 이력 저장소

## Background

Today, two user-attention channels exist in the dashboard, neither of which preserves a browsable history:
- `ws/session.call_user` alerts (`agents-plugin-tool/internal/wsdashboard/user_alert.go:140-226`) live in a RAM-only ring capped at 16 entries with a 30-minute TTL and vanish immediately on dismiss or daemon restart; there is no `GET` history endpoint or read/unread state.
- One-shot user alarms (`agents-plugin-tool/internal/wsalarm/store.go`) persist only currently armed alarms in SQLite (`user-alarms.db`) and delete rows once fired or cancelled.

Because local daemon swaps and busy multi-lead sessions happen frequently, missed `call_user` alerts and fired/cancelled alarms are lost. The owner requested an Alarm History trigger positioned immediately to the right of the topbar search pill (`#tkqs` / `검색 ⌘K`), backed by a durable unified history store and an interactive dropdown popover (approved interactive mockup: `ai-docs/assets/mockups/261206/topbar-alarm-history/index.html`, commit `758bf9231`).

## Decisions

- **D1 — Unified durable history store (`(2671)=a`):** Persist a unified history of `ws/session.call_user` alerts (`urgency: "normal"` and `"alarm"`) AND one-shot user alarm lifecycle events (`fired`, `cancelled`; active `armed` alarms also visible in the popover alongside history) in SQLite, bounded to the most recent 200 entries and 30-day retention, with a RAM cache so interactive `GET` reads perform zero disk I/O (`ai-docs/manuals/performance.md`).
- **D2 — Topbar placement & Electron disjoint drag-zone compliance (`(2672)=a`, `(2673)=ok`):** Place the bell trigger button inside `.top-center` immediately to the right of `#qsslot` (`#tkqs` search pill, `6px` gap), keeping the exact two empty `.tb-drag` sibling fillers untouched and adding zero `no-drag` rules (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-titlebar.css`, `testdata/titlebar.test.cjs`, `testdata/shell-topbar.browser.cjs`).
- **D3 — Trigger & popover interaction contract (`(2673)=ok`):**
  - Trigger button displays a bell icon + unread count badge (amber/red accent when any unread `alarm` exists; primary/blue accent when only `normal` unread exists; clean muted bell when 0 unread) and an active-armed subtle indicator when one-shot alarms are armed.
  - Clicking opens a viewport-clamped dropdown popover anchored to the bell button with: header ("알람 이력", unread pill, "모두 읽음"), filter pills (`전체`, `미확인`, `긴급`, `예약 알람`), unified chronological rows (urgency accent, title, message/condition preview, session + worktree/topic metadata chip, relative time, unread dot, and sibling cancel button for currently armed alarms), click-to-mark-read + navigate to the referenced session/topic, subtle "이력 비우기" action (preserves currently armed one-shot alarms; clears history entries only), retention hint ("최근 200건 · 30일 보관"), and clean empty state.
  - Real-time updates arrive over the existing dashboard SSE stream without polling.
- **D4 — Compatibility tier: T0.** Additive SQLite table/schema (or additive columns/tables in `user-alarms.db`), additive HTTP routes (`/api/alerts/history`, `/api/alerts/read`, `DELETE /api/alerts/history`), additive SSE event/fields, and additive UI/i18n keys. Older binaries ignore unknown tables/endpoints and continue operating normally.

## Constraints

- **Implementation Conventions (`AGENTS.md`):**
  - `ai-docs/manuals/performance.md` — RAM-first interactive reads (zero disk I/O on `GET /api/alerts/history` and SSE frames), delta appends to SQLite, bounded pruning (200 entries / 30d).
  - `ai-docs/manuals/dashboard-style.md` — borderless tonal surfaces, canonical CSS tokens, Dark & Light themes, responsive narrow-viewport behavior (`<= 820px` search pill collapse).
  - `ai-docs/manuals/frontend-typescript.md` — author new frontend alert-history UI module in TypeScript under `agents-plugin-tool/frontend/src/`, build with esbuild into `agents-plugin-tool/internal/wsdashboard/assets/generated/`.
  - `ai-docs/manuals/testing.md` — event-driven synchronization, CI-aware waits, and preserve Electron titlebar disjoint drag-zone tests (`titlebar.test.cjs`, `shell-topbar.browser.cjs`, `ide_shell_test.go`).
  - `ai-docs/manuals/release-compatibility.md` — maintain strict T0 additive compatibility.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep shipped dashboard UI/i18n project-neutral; update all 11 locale tables under `internal/wsi18n/tables/*.json`.

## Prior Art

- Approved interactive mockup (visual + interaction + mock-api reference): `ai-docs/assets/mockups/261206/topbar-alarm-history/` (`index.html`, `styles.css`, `app.js`, `mock-api.js`, commit `758bf9231`).
- Existing `call_user` runtime & banners: `agents-plugin-tool/internal/wsdashboard/user_alert.go`, `agents-plugin-tool/internal/wsdashboard/daemon_http.go:153-173`, `agents-plugin-tool/internal/wsdashboard/sse.go:639-665`, `agents-plugin-tool/frontend/src/user-alert.ts`.
- Existing SQLite alarm store & active popover: `agents-plugin-tool/internal/wsalarm/store.go`, `agents-plugin-tool/internal/wsdashboard/user_alarms.go`, `agents-plugin-tool/frontend/src/alarm-command.ts`.
- Topbar layout & drag-zone tests: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:128,200-203`, `dashboard-ide-shell.css:241-268,448-525`, `dashboard-titlebar.css:1-35`, `ide_shell_test.go:390-434`, `testdata/titlebar.test.cjs`, `testdata/shell-topbar.browser.cjs`.

## Phases

### Phase 1: Durable unified alert/alarm history store, HTTP/SSE endpoints, and RAM cache

- Extend `wsalarm` (or add a dedicated sibling SQLite table in `user-alarms.db`) with an append-only bounded unified history store (`alert_history`) and an in-memory ordered cache loaded once at daemon startup.
- Record:
  - Every `ws/session.call_user` dispatch (`alert_id`, `kind: "call_user"`, `urgency`, `reply_id`, `session_label`, `worktree`, `branch`, `topic`, `title`, `message`, `alarm_id`, `created_at`, `read_at`, `dismissed_at`).
  - Every one-shot alarm fire (`kind: "alarm_fired"`) and cancellation (`kind: "alarm_cancelled"`), preserving condition text, `reply_id`, `session_label`, `alarm_id`, and timestamp.
  - Mark `dismissed_at` / `read_at` when dismissed via `/api/alerts/<id>/dismiss` or marked read via `/api/alerts/read`.
- Enforce bounded retention (max 200 rows and 30 days) on write/startup without blocking interactive reads.
- Expose HTTP routes on the dashboard server:
  - `GET /api/alerts/history` — returns cached history entries, unread counts (`total_unread`, `alarm_unread`), and currently armed one-shot alarms (zero disk I/O on steady-state read).
  - `POST /api/alerts/read` — marks one entry (`id`) or all entries (`all: true`) as read and emits a lightweight SSE update so all open tabs stay synchronized.
  - `DELETE /api/alerts/history` — clears history records (never cancels armed one-shot alarms) and emits SSE sync.
- Add Go unit & HTTP/SSE tests verifying persistence across store reopen, 200-entry/30-day pruning, zero-disk-I/O cached reads, read/clear mutations, and armed-alarm preservation on history clear.

### Phase 2: Topbar bell trigger, unified history popover UI, i18n, and browser verification

- Add the bell trigger button immediately to the right of `#qsslot` inside `.top-center` in `dashboard.tmpl` and style it in `dashboard-ide-shell.css` / `dashboard.css`, preserving the exact two empty `.tb-drag` siblings with zero `no-drag` rules and responsive narrow-viewport behavior (`<= 820px`).
- Implement the TypeScript UI module under `agents-plugin-tool/frontend/src/` (porting the approved `ai-docs/assets/mockups/261206/topbar-alarm-history/` interaction and layout, wired to `/api/alerts/history`, `/api/alerts/read`, `DELETE /api/alerts/history`, existing alarm cancel endpoint, and SSE live updates) and rebuild `assets/generated/`.
- Support click-to-mark-read and navigation to the target session (and topic anchor when present), filter tabs (`전체`/`미확인`/`긴급`/`예약 알람`), "모두 읽음", "이력 비우기", and Dark/Light themes.
- Add localized strings across all 11 locale tables in `agents-plugin-tool/internal/wsi18n/tables/*.json` and ensure `wsi18n` tests pass.
- Update/add Go (`ide_shell_test.go`), Node (`titlebar.test.cjs`), frontend unit tests, and Chromium browser tests (`shell-topbar.browser.cjs` + dedicated alarm-history popover browser coverage) verifying disjoint drag-zone geometry, unread badge updates, filtering, mark-read, session/topic jump, and history clear.
