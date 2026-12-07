---
title: "상단 검색창 우측 알람·호출 통합 이력 버튼·팝오버 및 영속 이력 저장소"
related:
  261203-feat-user-alarm-and-call-user: prerequisite — introduced ws/session.call_user alerts, wsalarm SQLite active store, user-alert.ts banners, and alarm-command.ts active popover
  261206-feat-command-search-and-mini-assistant-chat: overlapping topbar surface — reworks the #qsslot/#tkqs search opener and shell-topbar tests; no ordering dependency, whichever lands second rebases markup and geometry assertions
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 982c95c8f7e42fdf
sage-review-completeness-reviewed: 982c95c8f7e42fdf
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
- **D4 — Compatibility tier: T0.** A separate SQLite store file (see D5), additive HTTP routes (`/api/alerts/history`, `/api/alerts/read`, `DELETE /api/alerts/history`), additive SSE event/fields, and additive UI/i18n keys. Existing binaries query only named active-alarm columns but reject user-alarms.db when PRAGMA user_version exceeds 1; T0 therefore depends on leaving `user-alarms.db` untouched, which D5 guarantees (agents-plugin-tool/internal/wsalarm/store.go#L111-L127, agents-plugin-tool/internal/wsalarm/store.go#L165-L177, agents-plugin-tool/internal/wsalarm/store.go#L207-L229).
- **D5 — History lives in its own SQLite file, not in `user-alarms.db` (`(2684)`).** A dedicated history store opens its own database file (e.g. `alert-history.db`) beside `user-alarms.db`, with its own `PRAGMA user_version`; `wsalarm.Store`'s schema, version, and file are not changed. Storage type: `ai-docs/manuals/performance.md` Type 2 small mutable state (at most 200 rows whose `read_at`/`dismissed_at` change in place) — SQLite, connection held from startup, RAM as the read source, one WAL commit per change. Rejected: an additive `alert_history` table inside `user-alarms.db` — any later history schema bump would raise that file's `user_version` and make older binaries fail `wsalarm.Open` with `ErrStoreNewer`, losing armed alarms on downgrade; it also couples history writes to the alarm store's single connection and lazy file creation.
- **D6 — One alarm fire is one history row (`(2685)`).** An alarm fires only when a lead calls `ws/session.call_user` with `alarm_id`; `DispatchUserAlert` then disarms it through `UserAlarmService.Disarm` → `wsalarm.Store.Disarm`, which is `Store.Cancel` (`agents-plugin-tool/internal/wsdashboard/user_alert.go:322-338`, `agents-plugin-tool/cmd/ws-mcp/useralarms.go:108-110`, `agents-plugin-tool/internal/wsalarm/store.go:331-334`). Record at the dispatch site: an accepted dispatch (`delivered`/`queued`) whose disarm succeeded becomes a single `kind: "alarm_fired"` row carrying the alert's `alert_id`, title, message, and urgency plus the alarm's condition, captured before disarm; any other dispatch (no `alarm_id`, or nothing disarmed) becomes a `kind: "call_user"` row. Never record from `wsalarm.Store.Cancel`/`Disarm` or its `WithOnChange` callback. Rejected: a `call_user` row plus a separate `alarm_fired` row — one fire would count twice in the unread badge, and the approved mockup shows one fired row; hooking `WithOnChange` — it carries only the reply ID and cannot tell a fire from a cancel.
- **D7 — Dismiss implies read; read implies dismiss (`(2678)`).** `POST /api/alerts/<id>/dismiss` sets `dismissed_at` and also `read_at` when unset. `POST /api/alerts/read` (single or `all`) sets `read_at` and also dismisses the affected `alert_id`s that are currently in `LocalAlertSink().Pending()` (at most 16), so other tabs drop those banners; IDs not pending publish nothing, because each `Dismiss` publishes into the 16-entry user-alert ring even for a non-pending ID (`user_alert.go:249-267`) and a 200-ID mark-all would evict live user-alert events. `dismissed_at` stays a separate audit field. Rejected: independent read and dismiss states — a banner the user already clicked (`frontend/src/user-alert.ts` posts dismiss on click) would stay unread in the bell, and reading in the popover would leave live banners in other tabs.
- **D8 — Cancellation rows (`(2679)`).** `alarm_cancelled` rows carry a `reason` and are recorded already read (the mockup's cancelled row is read): `reason: "user"` for cancels through `UserAlarmService.Cancel`/`CancelAll` (dashboard `DELETE /s/<rid>/alarms/<id>` and cancel-all, `/alarm` cancel); `reason: "session_closed"` for lead-close `PurgeSession`/`Watcher.OnLeadClosed` and startup `Reconcile` (`agents-plugin-tool/cmd/ws-mcp/useralarms.go:44-56,112-127`), with the session's alarm list snapshotted before the purge since `PurgeSession` returns only a count; because `Watcher.OnLeadClosed` purges in a goroutine (`agents-plugin-tool/internal/wsalarm/watcher.go:372-381`), write the `session_closed` rows only after the purge succeeds, and skip alarm IDs already recorded as `alarm_fired`. A fire's disarm (D6) is never a cancellation row. The history store therefore opens before `openUserAlarms` runs `Reconcile`. Rejected: skipping lead-close purges — an armed alarm would vanish from the popover with no trace.
- **D9 — Search+bell cluster stays centred, no spacer (`(2680)`).** The bell is a flex sibling of `#qsslot` inside `.top-center`, so the `#tkqs` pill shifts left by about half the bell width plus the gap. Retarget the `shell-topbar.browser.cjs` assertion that centres the pill at `vw/2` (±2px) to centre the `.top-center` content box (search+bell cluster) instead. Rejected: a balancing spacer or extra leaf on the left — it breaks D2's exact two empty `.tb-drag` siblings.
- **D10 — The mockup is the visual and interaction reference only (`(2681)`).** `mock-api.js` uses different names (`POST /api/alerts/clear {read_only}`, `POST /api/alerts/read {ids[]}`, `unread_count`, `kind: "user_alarm"` + `event`, a `read` boolean, `POST .../cancel`). The ticket's routes and fields are authoritative: `DELETE /api/alerts/history`, `POST /api/alerts/read {id} | {all: true}`, `total_unread`/`alarm_unread`, `kind` ∈ `call_user`/`alarm_fired`/`alarm_cancelled`, `read_at`, and the existing `DELETE /s/<rid>/alarms/<id>` for cancel. Port layout, visuals, and interaction; do not copy mock field names.
- **D11 — Cross-lead armed snapshot from RAM (`(2682)`).** Add an additive all-leads list method on `UserAlarmService` backed by `wsalarm.Store.Sessions` + `SnapshotForSession` (RAM only), returning each armed alarm with its owning `reply_id`; `GET /api/alerts/history` uses it. The row cancel button calls the existing `DELETE /s/<reply_id>/alarms/<id>` for the owning lead. Rejected: looping the per-lead `List`, which runs the hosted-lead authority check (`OpenHostedLead`) per lead and was built for single-lead HTTP calls.
- **D12 — Access posture, SSE channel, and stale-target navigation (`(2683)`).** The three new routes mirror `handleUserAlarms` (`agents-plugin-tool/internal/wsdashboard/user_alarms.go:61-80`): non-local requests get 404 (the bell hides when GET returns 404), writes require own origin (403 otherwise), and GET refuses cross-site fetches and foreign `Origin`. History sync uses a separate revision-only SSE event (new event name carrying `{rev}`; clients refetch the RAM-served GET), not the `LocalDashboardSink` user-alert ring (16 entries, `user_alert.go:143,194-207`), so sync bursts cannot evict pending user-alert events. Clicking a row whose session no longer exists still marks it read and shows an inline "session unavailable" hint instead of navigating. Rejected: pushing full history deltas through the user-alert ring.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- **Implementation Conventions (`AGENTS.md`):**
  - `ai-docs/manuals/performance.md` — RAM-first interactive reads (zero disk I/O on `GET /api/alerts/history` and SSE frames), delta appends to SQLite, bounded pruning (200 entries / 30d).
  - `ai-docs/manuals/dashboard-style.md` — borderless tonal surfaces, canonical CSS tokens, Dark & Light themes, responsive narrow-viewport behavior (`<= 820px` search pill collapse).
  - `ai-docs/manuals/frontend-typescript.md` — author new frontend alert-history UI module in TypeScript under `agents-plugin-tool/frontend/src/`, build with esbuild into `agents-plugin-tool/internal/wsdashboard/assets/generated/`.
  - `ai-docs/manuals/testing.md` — event-driven synchronization, CI-aware waits, and preserve Electron titlebar disjoint drag-zone tests (`titlebar.test.cjs`, `shell-topbar.browser.cjs`, `ide_shell_test.go`).
  - `ai-docs/manuals/release-compatibility.md` — maintain strict T0 additive compatibility.
  - `ai-docs/manuals/shipped-surface-boundary.md` — keep shipped dashboard UI/i18n project-neutral; update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/*.json`.

## Prior Art

- Approved interactive mockup (visual + interaction + mock-api reference): `ai-docs/assets/mockups/261206/topbar-alarm-history/` (`index.html`, `styles.css`, `app.js`, `mock-api.js`, commit `758bf9231`).
- Existing `call_user` runtime & banners: `agents-plugin-tool/internal/wsdashboard/user_alert.go`, `agents-plugin-tool/internal/wsdashboard/daemon_http.go:153-173`, `agents-plugin-tool/internal/wsdashboard/sse.go:639-665`, `agents-plugin-tool/frontend/src/user-alert.ts`.
- Existing SQLite alarm store & active popover: `agents-plugin-tool/internal/wsalarm/store.go`, `agents-plugin-tool/internal/wsdashboard/user_alarms.go`, `agents-plugin-tool/frontend/src/alarm-command.ts`.
- Topbar layout & drag-zone tests: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:128,200-203`, `dashboard-ide-shell.css:241-268,448-525`, `dashboard-titlebar.css:1-35`, `ide_shell_test.go:390-434`, `testdata/titlebar.test.cjs`, `testdata/shell-topbar.browser.cjs`.

## Prior Decisions

- 758bf9231 (2026-12-06, commit): "Sub Lead doc/mockup-only fast-merge request (zero runtime/code changes, node --check & MockApi smoke PASS)." — bearing: supports
- 261203-feat-user-alarm-and-call-user (2026-12-04, commit 35e79486): "Implement only Phase 1 Deliverables 1 and 2 of 261203-feat-user-alarm-and-call-user; leave the ticket unchanged and do not push or switch branches." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsalarm/store.go, internal/wsdashboard/user_alert.go, frontend/src/, internal/wsdashboard/assets/dashboard.tmpl |
| scope.surface | cross-module | alarm persistence, dashboard HTTP/SSE, frontend UI, and i18n |
| scope.new_public_symbol | yes | GET /api/alerts/history, POST /api/alerts/read, DELETE /api/alerts/history |
| scope.new_type_contract | yes | unified history entries, read mutations, unread counts and SSE sync payload |
| scope.test_surface | new-files | Phase 2 dedicated alarm-history browser coverage and frontend tests; existing internal/wsdashboard/ide_shell_test.go and testdata/shell-topbar.browser.cjs |
| complexity.reuse_points | confirmed | read LocalDashboardSink/UserAlertRouter in internal/wsdashboard/user_alert.go, wsalarm.Store in internal/wsalarm/store.go, and frontend/src/user-alert.ts and alarm-command.ts |
| complexity.side_effect_risk | high | durable lifecycle recording and read/clear mutations must preserve active alarms and existing alert delivery |
| risk.correctness | high | concurrent dispatch/disarm/cancel and bounded retention must keep SQLite, RAM and tabs consistent |
| risk.fit | moderate | unified history spans two existing channels and must preserve topbar drag geometry and responsive layout |
| risk.test | high | reopen, pruning, zero-I/O reads, cross-tab SSE and browser geometry require distinct verification |
| risk.security_or_contract | high | new history HTTP routes expose session metadata and mutate durable state; store.go#L165-L177 rejects newer schema versions |

## Phases

### Phase 1: Durable unified alert/alarm history store, HTTP/SSE endpoints, and RAM cache

- Add the dedicated history store from D5 (own SQLite file, `alert_history` table, own `user_version`) with an in-memory ordered cache loaded once at daemon startup; leave `wsalarm.Store` and `user-alarms.db` unchanged.
- Record (row fields: `alert_id`, `kind`, `urgency`, `reply_id`, `session_label`, `worktree`, `branch`, `topic`, `title`, `message`, `alarm_id`, `condition`, `reason`, `created_at`, `read_at`, `dismissed_at`):
  - Every `ws/session.call_user` dispatch at the dispatch site, as `call_user` or — for an accepted dispatch that disarmed its alarm — a single `alarm_fired` row (D6).
  - Every alarm cancellation as an already-read `alarm_cancelled` row with `reason` `user` or `session_closed` (D8); open the history store before `openUserAlarms` reconciles.
  - `read_at`/`dismissed_at` per D7: dismiss also reads; read also dismisses pending banners.
- Enforce bounded retention (max 200 rows and 30 days) on write/startup without blocking interactive reads.
- Expose HTTP routes on the dashboard server:
  - `GET /api/alerts/history` — returns cached history entries, unread counts (`total_unread`, `alarm_unread`), and currently armed one-shot alarms across all leads with their `reply_id` from the new all-leads RAM list (D11) (zero disk I/O on steady-state read).
  - `POST /api/alerts/read` — marks one entry (`id`) or all entries (`all: true`) as read and emits a lightweight SSE update so all open tabs stay synchronized.
  - `DELETE /api/alerts/history` — clears history records (never cancels armed one-shot alarms) and emits SSE sync.
  - All three follow D12's access posture; sync goes through D12's revision-only SSE event.
- Add Go unit & HTTP/SSE tests verifying persistence across store reopen, 200-entry/30-day pruning, zero-disk-I/O cached reads, read/clear mutations, armed-alarm preservation on history clear, one row per alarm fire (D6), dismiss↔read coupling (D7), cancellation reasons and read state including lead-close purge (D8), cross-lead armed listing (D11), and non-local 404 / cross-origin 403 (D12).

### Result (553043fe6) - 2026-12-07

- **Store** (`073a59310`): new `agents-plugin-tool/internal/wsalerthistory` — own `alert-history.db` (`alert_history` table, `user_version` 1, newer version → `ErrStoreNewer`), connection held from startup, named-column reads/inserts, RAM snapshot published through an atomic pointer so `Snapshot()` never waits on a WAL commit, one commit per change and none for an unchanged state, retention (200 rows / 30 days) pruned at open and inside each insert transaction plus read-time age filtering. `alert_id` is the row key; `alarm_cancelled` rows are stored read and dedupe against an existing fired/cancelled row for the same reply+alarm. `wsalarm.Store` and `user-alarms.db` are unchanged.
- **Dashboard** (`cc988b8c7`): `internal/wsdashboard/alert_history.go` — `GET`/`HEAD`/`DELETE /api/alerts/history` and `POST /api/alerts/read {id}|{all:true}` with `handleUserAlarms`' access posture; GET reads the revision before the snapshot and returns `entries` (+`session_available` from the in-memory index), `total_unread`, `alarm_unread`, cross-lead `armed` from the new RAM-only `UserAlarmService.ListAll()`, `max_entries`, `retention_days`. `DispatchUserAlert` records one row per accepted dispatch (`alarm_fired` with the condition captured before disarm, else `call_user`); the dismiss route also dismisses+reads the history row; read dismisses only banners currently pending. Revision-only SSE event `alert-history {rev}` (own hub, bumped by history changes and `UserAlarmsChanged`) sent on connect and on change to local rail/unframed streams.
- **Wiring** (`553043fe6`): `wsalarm.WatcherOptions.OnPurged` runs inside the watcher's tracked purge goroutine after a successful purge with the pre-purge snapshot; `cmd/ws-mcp` records `user` cancellations (`Cancel`/`CancelAll`) and `session_closed` purges (watcher, forgotten-session fallback, and a `reconcile()` wrapper used at open and after binding); the history store opens before `openUserAlarms` and closes after the alarms on both shutdown paths (`cmd/ws-mcp/dashboard_alarm_history.go`; `dashboard.go` shrank to 40,274 B).
- **Verification (leaf runs):** `go test -race -count=1 ./internal/wsalerthistory/ ./internal/wsalarm/` PASS; `go test -race -count=1 ./internal/wsdashboard/ -run 'Alert|Alarm|SSE|Dismiss'` PASS (65.7 s); `go test -race -count=1 ./cmd/ws-mcp/ -run 'Alarm|Alert|Dashboard'` PASS (30.3 s); full `go test -race -count=1 -timeout 30m ./cmd/ws-mcp/` failed only `TestHostedLauncherSurvivesReplacementAndRestartsRecordedBuild` for missing generated package assets (environmental; PASS after `python3 scripts/generate-package-assets.py`); `go vet` and `GOOS=windows go vet` on touched packages PASS. Integrated full-suite runs are recorded in Phase 2's Result.
- **Decisions:** a failed dispatch (no channel accepted) records nothing, because the caller retries; `call_user` rows leave `alarm_id` empty; `alert-history` is not sent to streams that name `?regions=` (sub-consumers such as the tracker drawer chat have no bell); a cancel-all writes one history commit per cancelled alarm (at most 16 per lead); cancellation dedupe also covers an existing `alarm_cancelled` row, so a user cancel racing a lead-close purge cannot double-record.

### Phase 2: Topbar bell trigger, unified history popover UI, i18n, and browser verification

- Add the bell trigger button immediately to the right of `#qsslot` inside `.top-center` in `dashboard.tmpl` and style it in `dashboard-ide-shell.css` / `dashboard.css`, preserving the exact two empty `.tb-drag` siblings with zero `no-drag` rules and responsive narrow-viewport behavior (`<= 820px`).
- Implement the TypeScript UI module under `agents-plugin-tool/frontend/src/` (porting the approved `ai-docs/assets/mockups/261206/topbar-alarm-history/` interaction and layout per D10, wired to `/api/alerts/history`, `/api/alerts/read`, `DELETE /api/alerts/history`, existing `DELETE /s/<reply_id>/alarms/<id>` cancel endpoint for the owning lead (D11), and D12's revision-only SSE event) and rebuild `assets/generated/`.
- Support click-to-mark-read and navigation to the target session (and topic anchor when present; a closed session shows the D12 "session unavailable" hint), filter tabs (`전체`/`미확인`/`긴급`/`예약 알람`), "모두 읽음", "이력 비우기", and Dark/Light themes.
- Add localized strings across all 11 locale tables in `agents-plugin-tool/internal/wsi18n/tables/*.json` and ensure `wsi18n` tests pass.
- Update/add Go (`ide_shell_test.go`), Node (`titlebar.test.cjs`), frontend unit tests, and Chromium browser tests (`shell-topbar.browser.cjs` + dedicated alarm-history popover browser coverage) verifying disjoint drag-zone geometry (with the centring assertion retargeted to the search+bell cluster per D9), unread badge updates, filtering, mark-read, session/topic jump and the closed-session fallback, and history clear.
- Verify visually against the approved mockup: capture the bell and open popover in Dark and Light themes and compare side by side with `ai-docs/assets/mockups/261206/topbar-alarm-history/index.html`.
