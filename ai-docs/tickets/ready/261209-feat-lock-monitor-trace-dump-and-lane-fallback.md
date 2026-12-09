---
title: "락 모니터 시야 트레이스 덤프·현재 세션 분석 요청 및 미등록 레인 default 폴백"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 07a46a2832a61739
---

# Lock Monitor Visible Trace Dump to Active Session and Unconfigured Lane Default Fallback

## Background

During heavy parallel Go build/test runs under `ws/exec.locked`, two observability and scheduling issues surfaced:

1. **Trace analysis workflow:** Instead of adding a new MCP read tool (which bloats the MCP tool catalog and requires agents to poll lock state), the owner wants to open the dashboard Lock Monitor, inspect/filter the visible runs, type a prompt directly inside the Lock Monitor (e.g., asking to optimize slow tasks), and send the currently visible lock rows as a structured trace dump attachment to the currently active dashboard session (`data-rid`).
2. **Unconfigured lane silent 1-slot bottleneck:** In `agents-plugin-tool/internal/wslock/profile.go#L95-L170`, `Profile.EffectiveLane` initializes `MaxConcurrent: 1` for any lane name not declared in `sys_lock_profile.json`. When a caller passes an unconfigured lane such as `"heavy"` on a 2-lane (`default`, `lite`) host, `wslock` silently creates an ad-hoc 1-slot lane instead of falling back to `"default"`, causing unexpected serialization while hiding the configuration mismatch.

## Decisions

- **(2657) Lock Monitor inline prompt + visible-row trace dump via existing composer endpoint (no new MCP tool):** Add a compact inline prompt input and "Analyze" ("분석 요청") action directly inside the Lock Monitor UI (`dashboard-locks.js` / `dashboard-locks-view.js`) rather than opening a second modal or adding a `ws/exec.locks` MCP tool. Submitting builds a structured text trace dump of the currently visible Lock Monitor view (`lk.view` filtered by active `lk.filter`, `lk.q`, timeline window `lk.span`/`lk.start`/`lk.follow`, plus `lk.view.hosts` slot summaries and visible active, queued, and history rows; profile metadata must be added because current hosts expose only `id`, `name`, `domain`, `status`, and `slots` (`agents-plugin-tool/internal/wsdashboard/lock_view.go#L136-L142`)) and posts the user's prompt plus the dump attachment as `textFiles` to the currently active dashboard session via the existing `POST /s/<rid>/message` route (`dashboard-composer-delivery.js:188-253, 588-609, 663-669`).
  - *Rejected:* Adding a new `ws/exec.locks` MCP tool (rejected by owner to keep agent-triggered observability out of MCP surface and drive analysis from what the user sees in Lock Monitor).
  - *Rejected:* Opening a separate confirmation modal for entering the prompt (rejected in favor of an inline prompt bar inside Lock Monitor).
- **(2660) Runtime auto-fallback for unconfigured lanes to `"default"` + verbatim UI annotation:** Update `wslock` runtime lane resolution (`agents-plugin-tool/internal/wslock/profile.go#L95-L170`) so any requested lane not declared in `sys_lock_profile.json` automatically falls back to the configured `"default"` lane's concurrency pool/capacity instead of silently creating a 1-slot ad-hoc lane. Preserve the caller's verbatim requested lane name and expose additive metadata in the dashboard lock view (`internal/wsdashboard/lock_view.go`, `dashboard-locks-view.js`, and the trace dump) indicating that the lane was unconfigured and fell back to `"default"` (e.g., `"프로필 미등록 (default 폴백)"` / localized label).
  - *Rejected:* UI-only annotation while leaving `wslock` runtime creating ad-hoc 1-slot lanes (rejected because unconfigured lane names from prompts/skills would still silently bottleneck execution to 1 slot).
- **(2664) Trace dump includes only rows matching the active filter/query:** Non-matching bars that the panel keeps visible but dimmed are excluded from the dump; the dump header records the active `lk.filter`, `lk.q`, and time window plus the count of excluded (dimmed) rows so the analyzing agent knows the view was filtered. Announced by (2657), which defines the dump as `lk.view` filtered by the active `lk.filter` and `lk.q`.
  - *Rejected:* Including dimmed non-matching bars - contradicts (2657)'s filtered-view definition and inflates the attachment with rows the user filtered out.
- **(2665) Fallback applies only when the profile declares a `"default"` lane:** A requested lane with no declared spelling (after `NormalizeLane`) falls back to the declared `"default"` lane and shares its physical slot pool and capacity. When the profile is missing, empty, malformed (`LoadProfile` "using exclusive defaults"), or declares no `"default"` lane, resolution keeps today's behavior: each lane resolves to its own exclusive 1-slot pool, with no fallback flag. Technical: profile-less over remap-to-implicit-default - remapping on a profile-less host would merge every lane into one 1-slot pool and serialize lanes that run in parallel today, a downstream-visible regression outside (2660)'s "configured default" scope and outside T0.
  - *Rejected:* Falling back to an implicit 1-slot `"default"` pool when none is declared.
  - *Rejected:* A separate pool that copies `"default"`'s capacity - oversubscribes the machine (default runs plus fallback runs) and contradicts (2660)'s "default lane's concurrency pool".
- **Compatibility Tier: T0 (transparent):** No new MCP tool or argument changes, no `/mcp` hello change, no `exec-lock-history.db` schema break. Lock Monitor UI payload additions (`lane_unconfigured` / `effective_lane` or equivalent additive JSON fields in `GET /api/locks`) are safely ignored by older clients.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- Follow `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surfaces, canonical CSS tokens, compact inline bar).
- Follow `ai-docs/manuals/live-ui-workflow.md` and `ai-docs/manuals/release-compatibility.md` (T0).
- Follow `ai-docs/manuals/testing.md` (event-driven sync, CI-aware bounded waits, zero arbitrary sleeps).
- Follow `ai-docs/manuals/performance.md` (do not add disk I/O or background polling to Lock Monitor; dump derives purely from already-loaded in-memory `lk.view` state).
- Keep all dashboard UI strings localized through the existing i18n catalog (`en` + `ko`).
- Never introduce a new MCP tool or alter `ws/exec.locked` required arguments.

## Prior Art

- Lock Monitor client state & filtering: `agents-plugin-tool/internal/wsdashboard/assets/dashboard-locks.js:191-210, 448-449, 638-655` and `dashboard-locks-view.js:94-107, 399-443, 627-690, 931-1023`.
- Active dashboard session identity & `POST /s/<rid>/message` with base64 `textFiles`: `dashboard.js:51-57`, `dashboard-session-swap.js:38-55, 109-115`, `dashboard-composer-input.js:67-76`, `dashboard-composer-delivery.js:188-253, 588-609, 663-669`.
- Lane profile resolution: `agents-plugin-tool/internal/wslock/profile.go#L95-L170`, `agents-plugin-tool/internal/wslock/lane_profile_test.go:166-168`, `agents-plugin-tool/internal/wsdashboard/lock_view.go:150-201`.

## Prior Decisions

- 6d2aba3ca (2026-12-09, commit): "Owner directive: default nice is zero on Linux/macOS; preserve Windows default 10 and explicit profile values." — bearing: constrains
- 67f917917 (2026-12-08, commit): "Keep locksView and history snapshots RAM-only; additive JSON fields preserve version-1 history and legacy API readers." — bearing: constrains
- fc8b2c824 (2026-12-08, commit): "Preserve version-1 filenames and lenient records for T0 coexistence; unchanged generations retain peer handles and perform zero record opens." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wslock/profile.go, lane_profile_test.go; internal/wsdashboard/lock_view.go and assets/dashboard-locks.js, dashboard-locks-view.js |
| scope.surface | cross-module | Profile.EffectiveLane runtime scheduling and dashboard /api/locks JSON plus session message delivery |
| scope.new_public_symbol | unknown | Additive metadata is planned; exported field/helper names and owners are not settled |
| scope.new_type_contract | yes | Planned effective_lane/lane_unconfigured metadata and structured text trace attachment |
| scope.test_surface | existing | agents-plugin-tool/internal/wslock/lane_profile_test.go; agents-plugin-tool/internal/wsdashboard/lock_view_test.go, locks_timeline_browser_test.go, testdata/locks-helpers.test.cjs |
| complexity.reuse_points | confirmed | Read Profile.EffectiveLane, lkMatch, lkHostGroup, lkHistBar, lkRunBar, composer prepareDelivery and post |
| complexity.side_effect_risk | high | Pool remapping changes admission contention while message submission triggers an active agent session |
| risk.correctness | high | Requested lane identity must remain distinct from physical pool identity across scheduling and history |
| risk.fit | moderate | Inline prompt must fit the existing panel and its dimmed-bar filter semantics |
| risk.test | high | Requires concurrency pool tests plus browser session-switch and attachment delivery coverage |
| risk.security_or_contract | high | Trace includes commands, cwd and session context; authenticated message delivery and mixed-version lock coexistence need verification |

## Phases

### Phase 1: Runtime Unconfigured-Lane Default Fallback and Lock Monitor Inline Trace Dump

1. **`wslock` runtime unconfigured-lane fallback to `"default"`:**
   - Update `Profile.EffectiveLane` (and lane scheduling/slot-pool resolution where lane names map to physical lock pools) so when a profile declares a `"default"` lane and a caller requests an unconfigured lane name, execution schedules onto the `"default"` lane's physical slot pool (shared with `"default"` callers, per (2665)) rather than an ad-hoc 1-slot lane, while preserving the verbatim requested lane name and emitting a clear notice/flag (`effective_lane`, `unconfigured` / `fallback_lane`).
   - Surface the verbatim requested lane + unconfigured-fallback indicator cleanly in `GET /api/locks` (`internal/wsdashboard/lock_view.go`), in Lock Monitor UI rows/tooltips (`dashboard-locks-view.js`), and inside the trace dump output.
   - Update `agents-plugin-tool/internal/wslock/lane_profile_test.go` and add tests covering unconfigured lane fallback to `"default"` (sharing its slots), configured lane exact match (including case-alias spellings), and the no-fallback cases of (2665): missing/empty/malformed profile and a profile without a `"default"` lane.
2. **Lock Monitor inline analyze prompt & visible-row trace dump:**
   - Add a compact inline prompt bar inside the Lock Monitor panel with a text input (sensible placeholder such as asking to analyze slow runs/bottlenecks), an "Analyze" / "분석 요청" submit button, and inline status/error feedback.
   - Build a deterministic client-side trace serializer from the current visible Lock Monitor state (`lk.view`, `lk.filter`, `lk.q`, `lk.span`, `lk.start`, `lk.follow`, `lk.sel`, `lk.view.hosts`, visible `active`, `queued`, and `history` entries matching `lkMatch` and the active time window (dimmed non-matching bars excluded and counted in the header, per (2664)), including lane profile metadata and unconfigured-lane fallback notices).
   - Submit the user's prompt + generated trace file (e.g., `lock-monitor-trace.md` or `.json` via base64 `textFiles`) to the currently active dashboard session (`document.documentElement`/`root` `data-rid`) via `POST /s/<rid>/message`, matching `dashboard-composer-delivery.js`'s exact payload shape.
   - Handle edge cases cleanly: missing/closed active session (`rid` unavailable), empty prompt (allow sensible default analyze prompt or require non-empty input with clear hint), empty visible rows (still allow or inform user clearly), and double-submit prevention while request is in flight.
   - Localize all new UI strings (`en` and `ko`).
3. **Verification:**
   - Run targeted Go unit/race tests (`ws/exec.locked` `lane: "default"` for the multi-package race run, `lane: "lite"` for the single targeted `-run` check, `WS_*` stripped; current host rule `policy.exec-locked-lane-discipline`): `go test -race ./internal/wslock ./internal/wslockview` and targeted `go test -race -run 'TestLock' ./internal/wsdashboard`.
   - Add and run targeted frontend/JS unit or browser tests verifying: (a) visible-row filtering matches rendered rows, (b) unconfigured lane badge renders verbatim name + fallback note, and (c) submitting the inline prompt sends `POST /s/<rid>/message` with prompt + base64 `textFiles` trace dump to the active session.
   - Run `go vet ./internal/wslock ./internal/wslockview ./internal/wsdashboard`.
