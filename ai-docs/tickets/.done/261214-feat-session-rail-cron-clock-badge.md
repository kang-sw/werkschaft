---
title: "세션 레일 크론·타이머 녹색 시계 배지 추가"
related:
  261214-feat-session-rail-user-exec-green-badge: direct UI and rail-projection precedent for green (--wb-ok) session-rail badge, hover metric, collapsed worktree rollup, and inline-rename hiding
  261122-feat-ws-cron-scheduled-prompts: established wscron scheduler, SQLite store, SetOnChange callback, and composer #cronbadge
  261126-feat-ws-worker-quota-exhaustion-hop-and-oneshot-cron: added one-shot timers (run_at > 0) to wscron
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 050b182f6bbd35f1
completed: 2026-12-14
---

# Session Rail Cron and One-Shot Timer Green Clock Badge

## Background

Hosted sessions can schedule recurring cron prompts and one-shot delayed timers through `ws/cron` (`internal/wscron`), but scheduled activity is currently visible only inside an open session's composer `#cronbadge` (`internal/wsdashboard/assets/dashboard-cron.js`). From the session rail, users cannot tell at a glance which sessions hold live recurring crons or pending one-shot timers without clicking into each session.

`wscron.Scheduler` already holds all active recurring crons and pending one-shot timers in RAM (`byOwner` keyed by owner `reply_id`, loaded once from `cron-schedules.db` at startup in `wscron.New`) and fires `SetOnChange` on every add, fire, settle/delete, inbox removal, or owner cleanup. However, two backend seams are missing for real-time rail rendering:

1. Neither `wscron.Scheduler` nor `wsdashboard.CronService` exposes a bulk RAM-only per-owner summary map for `railBaseView` to snapshot once per rail render (parallel to `DaemonOptions.HostedUserExecJobs`).
2. `Daemon.CronChanged` (`internal/wsdashboard/cron_routes.go`) updates `d.cron.revs[owner]` and calls `d.broker.signalAll()` without bumping a rail-visible revision or waking `railListRepoKey` (unlike `Daemon.ExecJobsChanged` in `daemon_runtime.go`), so rail SSE streams do not re-render when crons or timers are added, fired, or removed.

On the frontend side, `261214-feat-session-rail-user-exec-green-badge` established the `--wb-ok` green session-rail badge pattern (`.ubn`, collapsed worktree `.wt-rollup-ubn`, `session-hover` metric, and `railRename` hiding). Because `internal/wsdashboard/assets/dashboard-rail.js` is now at `40,811 B` of `ws/git.merge`'s `40,960 B` soft byte cap, adding the clock badge cleanly also requires trimming or moving an unrelated helper out of `dashboard-rail.js` into a sibling concatenated rail fragment (such as moving `railParallelToggle` into `dashboard-rail-worktree-actions.js`) while preserving `internal/frontendcontract/testdata/allowlist.tsv` pins.

## Decisions

- **`(3861)=a` (confirmed 2026-12-14):** Implement the session-rail cron green clock badge as a separate follow-up ticket cleanly building on the landed `261214-feat-session-rail-user-exec-green-badge` (`.ubn`) rail projection and green badge pattern rather than bundling it into the user-exec branch.
- **`(3862)=a` (confirmed 2026-12-14):** Display a green clock badge (`#i-clock` from `sprite.svg`, using the same `var(--wb-ok)` green visual tone and rail badge grammar as `.ubn`) on each session rail row whenever that session has `>= 1` active scheduled item (**recurring crons + pending one-shot timers** combined, own-session scoped since `wscron` schedules are owned by `reply_id`):
  - **Count == 1:** display the green `#i-clock` icon alone (no `×1` subscript and no subscript right-padding).
  - **Count >= 2:** display the green `#i-clock` icon with the bottom-right `aria-hidden` tabular subscript `×N` and matching two-/three-digit width padding modifiers (`data-digits="2"|"3"`).
  - **Tooltip (`title` / `aria-label`):** localized compact summary of the session's active schedules (total active count, recurring vs. one-shot breakdown and/or soonest fire time — never raw prompt bodies).
- **Compatibility tier:** **T0 (transparent).**
  - Purely additive in-memory `wscron` bulk summary accessor, additive Go `DaemonOptions` / `railInput` / `RailRow` / `railHover` fields, additive `Daemon.CronChanged` rail wake, additive dashboard HTML/CSS/JS, sibling rail JS file split, and additive keys across all 11 `wsi18n` locale tables. Zero changes to `cron-schedules.db` schema (`storeSchemaVersion = 1`), `ws/cron` MCP tool schema/arguments/output, `/mcp` hello, or config manifests.
- **Rejected:**
  - Bundling the cron clock badge into the user-exec green play badge branch (`(3861)` option b) — delays an already-finished badge and couples two distinct backends (`execjob` vs. `wscron`).
  - Counting recurring crons only and excluding pending one-shot timers (`(3862)` option b) — hides delayed one-shot timers waiting to wake the session.
  - Showing the clock badge only during the brief moment a cron fires (`(3862)` option c) — defeats at-a-glance visibility of sessions with armed background schedules.
  - Querying SQLite (`cron-schedules.db`) on rail renders — violates `ai-docs/manuals/performance.md` zero hot-path disk I/O rules.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Zero hot-path disk I/O & compact RAM state:** Read active schedule summaries strictly from `wscron.Scheduler`'s in-RAM `byOwner` map under lock (zero SQLite reads per render), snapshot once per `railBaseView` render outside `d.railInputs.sessions` (preserving snapshot caches), and carry only compact scalar summary fields (counts and soonest next-run timestamp if shown — never prompt bodies) in `RailRow` / `railHover`.
- **`dashboard-rail.js` file-size budget (`40,960 B`) & contract pins:** `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js` is currently `40,811 B` under `ws/git.merge`'s `defaultMergeSizeSoftBytes = 40 * 1024` (`agents-plugin-tool/internal/mcp/git_merge_size.go`). Keep `dashboard-rail.js` comfortably below `40,960 B` by moving an independent helper such as `railParallelToggle` (`dashboard-rail.js:709-757`) into a concatenated sibling asset such as `dashboard-rail-worktree-actions.js` (`21,607 B`, registered in `pages.go` and `asset_source_test.go`), while keeping `railBarQueue`, `railMarks`, `railScrollTo` (pinned in `internal/frontendcontract/testdata/allowlist.tsv:91-93`) and `railReveal*` (tested by `internal/wsdashboard/testdata/conv-reveal.test.cjs:94-96`) in `dashboard-rail.js`.
- **Icon rendering, static budget, compact-rail safety, and theme parity:** `#i-clock` in `sprite.svg` is stroke-based (`fill: none; stroke: currentColor`), unlike filled `#i-play` in `.ubn`; style `.cbn` in `var(--wb-ok)` with crisp dark/light contrast, no infinite CSS animations (`TestCSSInfiniteAnimationBudget`), no subscript right-padding when `count == 1`, narrow-container hide rules (`@container rail-s1 (max-width: 186px)`), and inline-rename hiding in `railRename`.
- **11-locale parity & client i18n prefix:** Add every new i18n key to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`TestOtherTablesHoldEveryEnglishKey`); any key read client-side (e.g., collapsed worktree rollup in `rail.js`) must use the `js.` prefix (`isClientKey` in `internal/wsi18n/i18n.go`).
- **Frontend fast-verification policy (`frontend-fast-verify-policy-20261213`):** Verify with `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify`, `python agents-plugin-tool/scripts/generate-package-assets.py --check`, `internal/frontendcontract`, and fast untagged `go test` on `w5090` via `ws/exec.locked` with explicit `sync_dirs` (`agents-plugin-tool`, `agents-plugin-wsflow`). Never run unfiltered `go test -tags browser ./internal/wsdashboard` sweeps.

## Prior Art

- `agents-plugin-tool/internal/wscron/scheduler.go` (`byOwner`, `SetOnChange`, `add`, `Delete`, `fire`, `onceSettledLocked`, `entryLeft`, `ConversationGone`, `Reconcile`) and `internal/wscron/dashboard.go` (`ListDashboard`).
- `agents-plugin-tool/cmd/ws-mcp/cron_hosted.go` (`sched.SetOnChange(d.CronChanged)`), `internal/wsdashboard/cron_routes.go` (`CronService`, `Daemon.CronChanged`), and `internal/wsdashboard/daemon_runtime.go` (`Daemon.ExecJobsChanged` waking `railListRepoKey`).
- `agents-plugin-tool/internal/wsdashboard/{daemon,daemon_start,rail,pageview_rail_build,pageview_rail_row,pageview_hover}.go` (`.ubn` RAM snapshot and `RailRow` / `railHover` projection).
- `agents-plugin-tool/internal/wsdashboard/assets/{dashboard.tmpl,sprite.svg,dashboard-rail-leads.css,dashboard-rail-overlays.css,rail.js,dashboard-rail.js,dashboard-rail-worktree-actions.js}`.

## Prior Decisions

- cca8a6ca20 (2026-12-14, commit): "Implements Phase 1 backend spine (items 1-2) of 261214-feat-session-rail-user-exec-green-badge with zero disk I/O and T0 compatibility." — bearing: supports
- a661456f15 (2026-12-14, commit): "Repair C of the v0.55.7 release gate (G2, G5, plus M4 and cron minors); strict T0 under release-compatibility (the opaque rev string and the route and SSE shapes are unchanged)" — bearing: constrains
- 017971f538 (2026-12-14, commit): "Pure T0 repair for immediate review sweep slice cd2e28340075..2074720339c1 (F1 missing wsi18n key across all 11 locale tables" — bearing: constrains
- 4b44986bc0 (2026-12-13, commit): "Governing Phase 2 contract (261212-feat-worktree-squad-leader-and-star-deprecation): badge renders strictly from authoritative RailRow.SquadLeader in every worktree regardless of Parallel Worktree Mode" — bearing: constrains
- b45a77f945 (2026-12-09, commit): "Leaf 4 of 261209-feat-tier-routing-custom-bundle-badges: join retained tier_bundle against the flat Global slug map (including Project-shadowed slugs)" — bearing: supports
- 7b16aaf3d7 (2026-12-08, commit): "Backend Performance Hotfix A addresses live pprof evidence of 22.48 GB allocated by Runner.Subtree in 3.8 minutes and 108 .git stats per 10 seconds from rail mode resolution." — bearing: constrains
- 80ed814d26 (2026-12-04, commit): "Follow the owner screenshot and delegate plan: exec badges must match robot badge height, inline alignment, and tiny bottom-right count while retaining warm amber theme ink and glow." — bearing: constrains
- 261126-feat-ws-worker-quota-exhaustion-hop-and-oneshot-cron (2026-11-26, Resolution): "Implemented Phase 1 (wscron/ws/cron one-shot RFC3339 at scheduling with T0 additive migration and writer-goroutine auto-delete)" — bearing: supports

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wscron/{scheduler,dashboard}.go, cmd/ws-mcp/{cron_hosted,dashboard}.go, internal/wsdashboard/{cron_routes,daemon,daemon_start,rail,pageview_rail_build,pageview_rail_row,pageview_hover}.go, internal/wsdashboard/assets/{dashboard.tmpl,dashboard-rail-leads.css,dashboard-rail-overlays.css,rail.js,dashboard-rail.js,dashboard-rail-worktree-actions.js}, internal/wsi18n/tables/ |
| scope.surface | cross-module | wscron.Scheduler summary method, wsdashboard.CronService, DaemonOptions, RailRow/railHover, cmd/ws-mcp wiring |
| scope.new_public_symbol | yes | new exported summary type/method on wscron.Scheduler, new wsdashboard.CronService/DaemonOptions wiring, and exported RailRow cron summary fields |
| scope.new_type_contract | yes | new wscron bulk summary struct/method signature and wsdashboard.CronService / DaemonOptions field additions |
| scope.test_surface | existing | agents-plugin-tool/internal/wscron/, internal/wsdashboard/{cron_routes_test.go,rail_exec_badge_test.go,rail_kid_busy_test.go}, internal/wsdashboard/testdata/conv-reveal.test.cjs, internal/wsi18n/keys_test.go, internal/frontendcontract |
| complexity.reuse_points | confirmed | wscron.Scheduler.byOwner and SetOnChange, Daemon.broker.wake(railListRepoKey), .sbn/.ebn/.qbn/.ubn and .wt-rollup-ubn CSS/JS grammar, sprite.svg #i-clock |
| complexity.side_effect_risk | moderate | Daemon.CronChanged wakes railListRepoKey and railBaseView adds per-render RAM snapshot without invalidating d.railInputs.sessions |
| risk.correctness | moderate | wscron RAM summary accuracy across recurring/one-shot/inbox-pending lifecycle, CronChanged rail SSE refresh, count==1 vs >=2 rendering, and wtRollup data-sig |
| risk.fit | moderate | spans wscron, cmd/ws-mcp, wsdashboard, and 11 wsi18n tables while splitting railParallelToggle out of 40,811 B dashboard-rail.js |
| risk.test | moderate | requires 11-locale wsi18n parity, TestRailSubagentIconCSSContract pin updates, conv-reveal.test.cjs and allowlist checks, plus w5090 exec.locked runs |
| risk.security_or_contract | low | T0 in-memory counts and localized summaries only with no prompt bodies exposed on rail and no DB/MCP/config schema changes |

## Phases

### Phase 1: Expose RAM-Only Cron/Timer Rail Summary, Wake Rail SSE, and Render Green Clock Badge

**Goal:** Show a real-time green `#i-clock` badge on session rail rows (icon-only for 1, subscript `×N` for `>= 2`, compact localized tooltip summary, plus matching hover metric and collapsed worktree rollup) whenever a session holds active recurring crons or pending one-shot timers, with zero hot-path disk I/O and clean file-size headroom.

**Scope:**
1. **RAM-only per-owner cron/timer summary (`internal/wscron`, `cmd/ws-mcp`):**
   - Add a read-only RAM summary method on `wscron.Scheduler` (and `wsdashboard.CronService` / `DaemonOptions` wiring in `cmd/ws-mcp/cron_hosted.go` and `cmd/ws-mcp/dashboard.go`) that snapshots active per-owner counts from `s.byOwner` under `s.mu` (total active schedules, recurring count, one-shot count, and soonest `next` time if included in tooltip summary; zero SQLite access).
   - Add unit tests in `internal/wscron` verifying accurate RAM summary updates across recurring add/fire/delete, one-shot add/retry/settle-drop, inbox removal, and `ConversationGone`/`Reconcile`.
2. **Real-time rail SSE refresh & projection (`internal/wsdashboard`):**
   - Update `Daemon.CronChanged` (`internal/wsdashboard/cron_routes.go`) so schedule mutations wake the session rail (`d.broker.wake(railListRepoKey)` and rail-visible revision/change signal matching `Daemon.ExecJobsChanged`), ensuring rail badges update live when crons/timers are added, fired, settled, or deleted without full-page reloads.
   - Snapshot the per-owner cron summary once per `railBaseView` render (`rail.go`) outside `d.railInputs.sessions`, thread compact own-session cron summary fields into `railInput`, `RailRow`, and `railHover` (`pageview_rail_build.go`, `pageview_rail_row.go`, `pageview_hover.go`), and leave unrelated activity/close-risk signals (`r.Active`, `data-bg`, `hoverActivity`, `brainExecJobCount`, `remoteTaskCounts`) unchanged.
3. **Rail badge template, CSS, collapsed worktree rollup, hover card, file-size split, and i18n (`internal/wsdashboard/assets/`, `internal/wsi18n/`):**
   - Render the green `.cbn` clock badge (`#i-clock`, `data-cron`, `data-digits` when `>= 2`, localized `title`/`aria-label`, and `aria-hidden` `.d-cbn-sub` `×N` only when `count >= 2`) alongside `.sbn`/`.ebn`/`.ubn` in `dashboard.tmpl` (`rrow`).
   - Style `.cbn` (stroke-based `#i-clock` in `var(--wb-ok)`, no extra right-padding when `count == 1`, subscript `×N` and `data-digits="2"|"3"` when `>= 2`, narrow-container hide rule, static with zero infinite animations) in `dashboard-rail-leads.css`, and style the hover metric icon in `dashboard-rail-overlays.css`.
   - Add a matching cron summary metric to `session-hover` (`dashboard.tmpl`) and a green `.wt-rollup-cbn` rollup badge to collapsed worktree headers in `rail.js` (`wtRollup`, including total cron count in `data-sig`).
   - Add `.cbn` to `railRename`'s `hide:` array in `dashboard-rail.js`, and move `railParallelToggle` (`dashboard-rail.js:709-757`) into `dashboard-rail-worktree-actions.js` so `dashboard-rail.js` remains well below `40,960 B` without moving `internal/frontendcontract/testdata/allowlist.tsv`-pinned functions or `railReveal*`.
   - Add all new i18n keys (badge tooltip/aria-label for 1 vs. plural / breakdown, hover metric label, and `js.`-prefixed collapsed worktree rollup tooltip) to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`.
4. **Verification:**
   - Update affected literal CSS/contract test pins (`TestRailSubagentIconCSSContract` in `internal/wsdashboard/rail_kid_busy_test.go`, etc.) as needed.
   - Add targeted unit tests covering `wscron` RAM summary lifecycle, `Daemon.CronChanged` waking rail updates, `railRow`/`session-hover` rendering for `0`, `1` (icon-only, no subscript), and `>= 2` (subscript `×N`, recurring + one-shot combined), collapsed worktree `.wt-rollup-cbn` rollup, `railRename` hiding `.cbn`, `railParallelToggle` behavior after extraction, CSS animation/selector contracts, and 11-locale i18n key/placeholder parity.
   - Run `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify`, `python agents-plugin-tool/scripts/generate-package-assets.py --check`, and targeted `w5090` `ws/exec.locked` (`sync_dirs: ["agents-plugin-tool", "agents-plugin-wsflow"]`) Go tests for `internal/wscron`, `internal/wsdashboard`, `internal/wsi18n`, `internal/frontendcontract`, and `cmd/ws-mcp`.
   - Verify `dashboard-rail.js` byte size is comfortably below `40,960 B`, record `### Result`, and report `next: merge`.

### Result (1fa49b5b8c) - 2026-12-14

**Landed** (`df2bfc1217..1fa49b5b8c`):
- `44624b50f2` — `wscron.OwnerSummary{Recurring, Once}` + `Total()`, `Scheduler.Summaries()` (bulk, RAM-only under `s.mu`); optional `wsdashboard.CronSummaryService` extension on the bound `CronService` (implemented by `cmd/ws-mcp` `cronDashboard`); `railBaseView` snapshots `cronSummaries()` once per render outside `d.railInputs.sessions`; `railInput.OwnCronRecurring/OwnCronOnce`, `RailRow.OwnCronJobs/OwnCronRecurring/OwnCronOnce`, `railHover` same; `SetCron`/`CronChanged` wake `railListRepoKey`.
- `196c929ff0` — green `.cbn` `#i-clock` row badge (count 1 icon-only, no `data-digits`/subscript/right padding; ≥2 `×N` + `data-digits`), localized breakdown tooltip (`rail.cron.summary`, never prompt bodies), `session-hover` `.rhc-metric.cron` with `hover.cron.breakdown`, collapsed worktree `.wt-rollup-cbn` (cron total in `data-sig`, `js.rail.cron.count`), stroke-based `var(--wb-ok)` CSS with narrow-container hide and no animations, `.cbn` in `railRename` hide list, `railParallelToggle` moved verbatim to `dashboard-rail-worktree-actions.js` (allowlist-pinned `railBarQueue`/`railMarks`/`railScrollTo` and `railReveal*` untouched), 4 new keys in all 11 locale tables.
- `e2b6418a65` — performance review repair: `Scheduler.Summary(owner)`; `CronChanged` wakes the rail only when that owner's counts change (cron rev bump + `signalAll()` stay unconditional for the composer `#cronbadge`); `wtRollup` scopes the `.cbn svg` lookup.
- `1fa49b5b8c` — `SetCron` seeds the comparison baseline from `Summaries()` so removing a boot-loaded schedule still wakes the rail.

**Sizes:** `dashboard-rail.js` 39,173 B (was 40,811 B; cap 40,960 B), `dashboard-rail-worktree-actions.js` 23,272 B.

**Verification (integrated, local `ws/exec.locked`; `exec.lock_profiles` is empty so no remote profile):** `go vet` (wscron, wsdashboard, cmd/ws-mcp, wsi18n) 0 warnings; `go test -count=1 -timeout 40m ./internal/wscron ./internal/wsi18n ./internal/frontendcontract ./cmd/ws-mcp ./internal/wsdashboard ./internal/wstestutil` all ok (untagged; no `-tags browser` sweep); `node agents-plugin-tool/frontend/build.mjs --install` ok; `npm run --prefix agents-plugin-tool/frontend verify` 3869 pass / 0 fail / 3 pre-existing skips + `TestFrontendSourceContract` ok; `generate-package-assets.py --check` ok.

**Decisions:**
- Summary access goes through an optional `CronSummaryService` on the `SetCron`-bound service, not a new `DaemonOptions` field: the scheduler opens after `StartDaemon`, and existing `CronService` fakes keep compiling.
- The tooltip shows total plus the recurring/one-shot split, with no soonest fire time (a timestamp would go stale between renders).
- Rail wakes are gated on per-owner count changes because the scheduler notifies on every fire, inbox drain and retry.

**Notes:** `testdata/rail-worktree-toggle.test.cjs` already fails at base `df2bfc1217` (`.rficons` `margin-left: 0` vs expected `auto`); this change does not touch it.


## Resolution (2026-12-14)

Green session-rail #i-clock badge for active crons + pending one-shot timers (RAM-only wscron summaries, count-gated rail wake, hover metric, collapsed rollup, 11 locales); dashboard-rail.js trimmed to 39,173 B by moving railParallelToggle.
