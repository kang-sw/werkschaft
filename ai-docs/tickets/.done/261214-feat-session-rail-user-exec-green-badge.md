---
title: "세션 레일 사용자 실행(user exec) 녹색 재생·아래첨자 개수 배지 추가 및 에이전트 배지 분리"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: 86df5047e597e1cd
sage-review-design-reviewed: 86df5047e597e1cd
completed: 2026-12-14
---

# Session Rail User-Exec Green Play Badge and Agent/User Exec Badge Separation

## Background

When a user triggers a shell execution from the dashboard — via a composer `!` command, a registered user-command card, or an approved user-alert command — the launch pipeline tags the job with `execjob.OriginUser` (distinct from `execjob.OriginAgent`). However, the session rail's existing amber exec badge (`.ebn`) currently reads combined running counts across both origins (`Hosted.RunningOwners()`), so user-triggered jobs and agent background execs are indistinguishable on the rail.

The backend already maintains incremental in-memory per-origin running counters (`hudIndexLocked` in `internal/execjob/hosted_hud_journal.go`) and already exposes an agent-only map (`Hosted.RunningAgentOwners()`), while the composer user-command trigger already establishes the green play glyph visual language (`var(--wb-ok)` / `.ucmd-play`). Exposing an own-only user-origin count map and rendering a matching green play rail badge while narrowing the amber badge to agent-only executions lets users see agent vs. user shell activity at a glance with zero disk I/O.

## Decisions

- **`(3839)=a` (confirmed 2026-12-14):** Separate the rail exec badges cleanly with zero double-counting:
  - Existing **amber exec badge** (`.ebn`) counts **agent-originated executions only** (`OriginAgent`, preserving existing descendant agent rollup via `Hosted.RunningAgentOwners()`).
  - New **green play badge** counts **user-originated executions only** (`OriginUser`), covering all user-origin launch paths converging on `cmd/ws-mcp/composer_exec.go` (composer `!` commands, registered user-command cards, and approved alert commands) and excluding detached direct terminal PTY sessions (`internal/wsdashboard/terminals.go`).
- **`(3840)=ok` (confirmed 2026-12-14):**
  1. **Aggregation scope:** The green user-exec badge counts the session's **own** running `OriginUser` jobs only (matching the exec HUD's owner-scope model in `frontend/src/exec-hud-model.ts` / `internal/wsdashboard/exec_hud.go`, where user jobs are owner-scoped and subtree scope is agent-only).
  2. **UI grammar & styling:** Reuse the existing session rail badge grammar in `dashboard-rail-leads.css` (18px height, 13px icon, bottom-right `8.5px` weight `800` tabular subscript `×N`, two-/three-digit padding modifiers, narrow-container hover/focus auto-hide, accessible localized `title` and `aria-label` in `ko.json` and `en.json` with `aria-hidden` count subspan) paired with a green play icon using `var(--wb-ok)` / dark-and-light theme contrast aligned with `.ucmd-play`.
  3. **Compatibility tier:** **T0 (transparent)** — pure in-memory counter exposure and additive dashboard rail HTML/CSS rendering; zero disk I/O, zero SQLite/ring schema changes, and zero MCP tool, `/mcp` hello, or config manifest changes.
- **`(3849)` [announced] (confirmed 2026-12-14):** Add the new rail user-exec i18n keys to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`en.json` plus all 10 non-English locale tables, extending `(3840)=ok` item 2's `ko.json`/`en.json` mention) — required by `TestOtherTablesHoldEveryEnglishKey` (`agents-plugin-tool/internal/wsi18n/keys_test.go#L307-L325`).
- **`(3850)` [technical] (confirmed 2026-12-14):** Keep `wsagent.Runner.ExecLiveCounts()` (`r.exec.live`) combined and expose additive `ExecLiveAgentCounts()` (reading existing `r.exec.liveAgent`) and `ExecLiveUserCounts()` (reading a new `r.exec.liveUser` populated via an optional `userExecJobs` interface `RunningUserOwners() map[string]int`, without merging agent web-research counts), wired through optional `DaemonOptions.HostedAgentExecJobs` and `DaemonOptions.HostedUserExecJobs` (falling back to `HostedExecJobs` when `HostedAgentExecJobs == nil`).
- **`(3851)` [technical] (confirmed 2026-12-14):** Hide `.ebn` and the new user-exec badge alongside `.sbn` in `railRename`'s `hide:` array (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail.js#L694`) so inline badges beside `.rid` never crowd `<input class="drinp">` on compact rails.
- **`(3852)=a` (confirmed 2026-12-14):** Keep non-badge consumers of `DaemonOptions.HostedExecJobs` / `RailRow.OwnExecJobs` (`r.Active` finish notifications in `rail_layout.go#L1408`, `data-bg="1"` close-risk warning in `dashboard.tmpl#L625` / `rail.js#L457`, `hoverActivity` in `pageview_rail_row.go#L451`, `brainExecJobCount` in `companion_brain_route.go#L384-L385`, and `remoteTaskCounts` in `remote_task_counts.go#L16`) combined (counting both agent-origin and user-origin jobs), while separating rail badge data via the dedicated agent/user accessors (`(3850)`).
- **`(3853)=a` (confirmed 2026-12-14):** Add separate user-exec display to both collapsed worktree rollups and session hover cards in Phase 1:
  - Add a green `.wt-rollup-ubn` badge to collapsed worktree headers (`wtRollup` in `rail.js#L912-L990`, summing own user-exec counts across hidden rows with matching CSS in `dashboard-rail-leads.css`).
  - Add a separate user-exec metric in `session-hover` (`dashboard.tmpl#L632`) alongside the agent-only `Hover.Execs` metric (ensuring `Hover.Execs` breakdown sums own agent + descendant agent counts only).
- **Rejected:**
  - Keeping the amber badge as a combined agent+user total alongside a green user subset badge (`(3839)` option b) — causes one user execution to double-count across two badges.
  - Including detached direct terminal PTY sessions (`wsdashboard/terminals.go`) in the green user-exec badge — separate execution system outside `execjob`.
  - Querying SQLite or job history files during rail renders — violates `ai-docs/manuals/performance.md` and `DaemonOptions.HostedExecJobs` memory-only requirements.
  - Modifying `wsagent.Runner.ExecLiveCounts()` in place to return agent-only counts (`(3850)`) — `r.exec.live` drives runner lifecycle (`execLive` / `ownsLiveExec`) and existing tests/callers expect combined counts.
  - Leaving `.ebn` and the new user-exec badge visible during inline rail rename (`(3851)`) — crowds the inline rename input on narrow rails.
  - Narrowing `r.Active`, `hoverActivity`, `brainExecJobCount`, and `remoteTaskCounts` to agent-only while keeping only `data-bg="1"` combined (`(3852)` option b) — risks unintended regressions in finish notifications, companion pet activity, and remote task counts.
  - Adding `.wt-rollup-ubn` in collapsed worktree rollups only while leaving `session-hover` agent-only (`(3853)` option b), or deferring both collapsed rollup and hover user-exec indicators to a follow-up (`(3853)` option c) — leaves active user-origin executions invisible when collapsing a worktree or inspecting the hover card.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- **Zero disk I/O & O(1) accounting:** Use existing incremental in-memory per-origin counters (`hudIndexLocked`); never scan SQLite, job files, or full job lists on rail renders (`DaemonOptions.HostedExecJobs`).
- **Compact rail safety & theme parity:** The new green badge must join the shared layout, digit-spacing (`data-digits="2"` / `data-digits="3"`), and narrow-container hide selectors in `dashboard-rail-leads.css` (and inline-rename hide array in `dashboard-rail.js#L694`) so it never crowds row action buttons or rename inputs on narrow rails, and must remain legible in both dark and light themes.
- **Frontend authoring & fast verification (`frontend-fast-verify-policy-20261213`):** Pass `node agents-plugin-tool/frontend/build.mjs --install` (`agents-plugin-tool/frontend/build.mjs`), `npm run --prefix agents-plugin-tool/frontend verify`, `python agents-plugin-tool/scripts/generate-package-assets.py --check`, `internal/frontendcontract`, and fast untagged `go test` (on `w5090` via `ws/exec.locked` with explicit `sync_dirs`). Never run unfiltered `go test -tags browser ./internal/wsdashboard` sweeps.

## Prior Art

- `agents-plugin-tool/internal/execjob/hosted.go` (`RunningOwners`, `RunningAgentOwners`) and `agents-plugin-tool/internal/execjob/hosted_hud_journal.go` (`hudIndexLocked`).
- `agents-plugin-tool/internal/wsdashboard/rail.go` and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-rail-leads.css` (`.sbn`, `.ebn` badge layout, subscript, digit-width padding, and narrow-container hiding).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer-ucmd.js` / `dashboard-composer.css` (`.ucmd-play`, `var(--wb-ok)` green play icon).
- `agents-plugin-tool/internal/execjob/hosted_rail_counts_test.go` (existing rail count origin fixtures).

## Prior Decisions

- 04593eed5f (2026-12-14, commit): "Owner standing auto-merge directive (3788)=a on develop; T0 in-memory runtime hold/delivery ordering fix with zero on-disk/MCP/wire schema changes." — bearing: supports
- 3c856dafb7 (2026-12-14, commit): "Compacting = AgentSessionMeta.Compacting && reg.Hosted && live && lifecycle not archived/pending_deletion (sessionCompacting helper shared by railRow, buildSessionView, buildIndexView)" — bearing: supports
- 4b44986bc0 (2026-12-13, commit): "Badge design: inline 15x15px borderless Material tonal primary chip (.sqb with 10px #i-squad-leader crown, margin-left: -2px, color-mix primary tint per dashboard-style.md) placed immediately after" — bearing: constrains
- 893d592436 (2026-12-12, commit): "Use an 8192-entry/1 MiB charged identity ring instead of full-history snapshot diffing; scope/root/open generation/tree digest and sequence are authenticated by a per-Hosted secret." — bearing: constrains
- 5b93f526a9 (2026-12-12, commit): "Project and ReplyID are the complete stable sort key; never cache effective closure, OwnedLive, Live or Lifecycle." — bearing: constrains
- 261205-feat-8fps-digital-spinner-and-motion-system (2026-12-05, Decisions): "Rejected alternatives: - 2A (static icon + 2Hz antenna pixel / terminal cursor) — adds unnecessary rail-wide tick updates when the lead .hb ring already signals live activity." — bearing: constrains
- 90b0baa4e9 (2026-12-04, commit): "Implements single-line .s1 compact rail row layout (dashboard-rail.css 38,662 B < 40,960 B, :has( count = 1, cb43ac046 left-gutter preserved), C1 subscript .sbn robot badge" — bearing: constrains
- 4233c4c385 (2026-11-24, commit): "Strictly T0 transparent: additive omitempty JSON fields (owner_id, owner_label, owner_depth, owner_path; bg_exec_count, bg_exec_self, bg_exec_desc), additive /s/<reply-id>/exec/bg/... routes" — bearing: constrains

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/execjob/hosted.go, internal/wsagent/exec_lifecycle.go, cmd/ws-mcp/dashboard.go, internal/wsdashboard/{daemon,rail,pageview_rail_build,pageview_rail_row,pageview_hover}.go, internal/wsdashboard/assets/{dashboard.tmpl,dashboard-rail-leads.css,rail.js,dashboard-rail.js}, internal/wsi18n/tables/ |
| scope.surface | cross-module | Hosted.RunningUserOwners() in execjob, Runner ExecLiveAgentCounts/ExecLiveUserCounts in wsagent, DaemonOptions/RailRow/RailHover in wsdashboard, cmd/ws-mcp/dashboard.go |
| scope.new_public_symbol | yes | Hosted.RunningUserOwners() in internal/execjob, Runner.ExecLiveAgentCounts()/ExecLiveUserCounts() in internal/wsagent, DaemonOptions.HostedAgentExecJobs/HostedUserExecJobs and RailRow/RailHover fields in internal/wsdashboard |
| scope.new_type_contract | no | additive map[string]int getters and optional DaemonOptions/RailRow/RailHover fields; existing ExecLiveCounts/HostedExecJobs remain combined |
| scope.test_surface | existing | agents-plugin-tool/internal/execjob/hosted_rail_counts_test.go, internal/wsdashboard/rail_exec_badge_test.go, internal/wsi18n/keys_test.go, internal/frontendcontract |
| complexity.reuse_points | confirmed | hudIndexLocked in hosted_hud_journal.go, .sbn/.ebn/.qbn and .wt-rollup-ebn rules in dashboard-rail-leads.css, wtRollup in rail.js, --wb-ok/.ucmd-play, #i-play in sprite.svg |
| complexity.side_effect_risk | moderate | DaemonOptions.HostedExecJobs stays combined for r.Active, data-bg, hoverActivity, brainExecJobCount, and remoteTaskCounts while rail badges and hover metrics split agent vs. user counts |
| risk.correctness | moderate | concurrent agent+user separation without double-counting, hover breakdown arithmetic (own agent + descendant agent == Hover.Execs), Runner liveAgent/liveUser wiring, and wtRollup cache signature |
| risk.fit | moderate | spans execjob, wsagent, cmd/ws-mcp, wsdashboard, and wsi18n across compact rail CSS and splitRailRows |
| risk.test | moderate | TestOtherTablesHoldEveryEnglishKey requires all 11 locale tables, plus CSS invariant tests and w5090 exec.locked verification |
| risk.security_or_contract | low | T0 in-memory owner counts and localhost HTML/CSS only; no MCP, config, or disk schema changes |

## Phases

### Phase 1: Separate Agent-Only Amber Badge and Add Own User-Exec Green Play Badge on Session Rail

**Goal:** Show running user-originated executions as a distinct green play badge with subscript count on each session rail row while narrowing the existing amber exec badge to agent-originated executions only, with zero disk I/O and clean dark/light compact-rail layout.

**Scope:**
1. **In-memory user-origin count exposure (`internal/execjob`):**
   - Expose a memory-only per-owner user-origin running map (e.g., `RunningUserOwners()`) parallel to `RunningAgentOwners()`, backed by the existing incremental `hudIndexLocked` per-origin counters.
   - Update/add unit tests in `internal/execjob/hosted_rail_counts_test.go` verifying agent-only vs. user-only separation when both run concurrently on the same session and across parent/descendant sessions.
2. **Runner & rail data/delta wiring (`internal/wsagent`, `cmd/ws-mcp`, `internal/wsdashboard`):**
   - In `internal/wsagent/exec_lifecycle.go`, keep `ExecLiveCounts()` (`r.exec.live`) combined and add an optional `userExecJobs` interface (`RunningUserOwners() map[string]int`), `r.exec.liveUser` (populated without merging agent web-research counts), `ExecLiveAgentCounts()`, and `ExecLiveUserCounts()`.
   - In `cmd/ws-mcp/dashboard.go` and `internal/wsdashboard` (`daemon.go`, `daemon_start.go`, `rail.go`, `pageview_rail_build.go`, `pageview_rail_row.go`, `pageview_hover.go`), keep `DaemonOptions.HostedExecJobs` (`agents.ExecLiveCounts`) and `RailRow.OwnExecJobs` combined so non-badge consumers (`r.Active`, `data-bg="1"`, `hoverActivity`, `brainExecJobCount`, `remoteTaskCounts`) preserve existing behavior (`(3852)=a`), and add optional `DaemonOptions.HostedAgentExecJobs` (`agents.ExecLiveAgentCounts`, falling back to `HostedExecJobs` when `nil`) and `DaemonOptions.HostedUserExecJobs` (`agents.ExecLiveUserCounts`) so:
     - The amber badge (`.ebn`) and `SubtreeExecJobs` / `Hover.Execs` use agent-only counts (`OwnAgentExecJobs` + agent descendant rollup, with `Hover.OwnExecJobs` / breakdown using own agent count so `own + desc == Hover.Execs`), never double-counting user-origin jobs.
     - The new green badge and `Hover.OwnUserExecJobs` carry the session's own `OriginUser` running count (`OwnUserExecJobs`, no descendant rollup).
     - Live rail updates/deltas refresh both badges and hover sources cleanly when jobs start and finish without full-page reloads or disk I/O.
3. **Badge template, CSS, rollup/hover, inline rename, and i18n (`internal/wsdashboard/assets/`, `internal/wsi18n/`):**
   - Add the green play icon badge (e.g. `.ubn` with `#i-play` icon and `.d-ubn-sub` `×N` subscript, `data-userexec`, `data-digits`) alongside `.sbn`/`.ebn` in `dashboard.tmpl` (`rrow`) with localized `title` and `aria-label` strings and an `aria-hidden` subscript count.
   - Add a matching green `.wt-rollup-ubn` badge to collapsed worktree headers in `rail.js` (`wtRollup`, summing own user-exec counts across hidden rows and including the user-exec total in the `data-sig` cache key) and add a separate user-exec metric in `session-hover` (`dashboard.tmpl#L632`, guarded in the `rhc-metrics` visibility check) alongside the agent-only `Hover.Execs` metric (`(3853)=a`).
   - Add all new i18n keys (rail badge tooltip/aria-label, collapsed worktree rollup tooltip, hover metric label) to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`en.json` plus 10 non-English locales, required by `TestOtherTablesHoldEveryEnglishKey` in `agents-plugin-tool/internal/wsi18n/keys_test.go#L307-L325`); any key read client-side by `wtRollup` in `rail.js` must use the `js.` prefix so `isClientKey` (`agents-plugin-tool/internal/wsi18n/i18n.go#L300-L308`) exports it to `window.wsI18n.t`.
   - Style the badge and `.wt-rollup-ubn` in `dashboard-rail-leads.css` using `var(--wb-ok)` (with crisp dark and light theme contrast), explicitly setting `fill: currentColor` on the `#i-play` icon rule (since `sprite.svg#L45` inherits `fill: none; stroke: currentColor` unlike filled `.ucmd-play`, and keeping the badge static with no infinite CSS animation per `TestCSSInfiniteAnimationBudget`), joining the shared layout, digit-padding (`data-digits="2"` / `data-digits="3"`), and narrow-container hide selectors so row hover actions remain unobstructed, and adding `.ebn` and the new user-exec badge to `railRename`'s `hide:` array in `dashboard-rail.js#L694`.
4. **Verification:**
   - Update affected literal test pins (`TestRailSubagentIconCSSContract` in `internal/wsdashboard/rail_kid_busy_test.go#L151-L190` for the extended `.rail :is(.sbn, .ebn, .qbn, .ubn)` / subscript selectors, and `TestRailExecBadge` in `internal/wsdashboard/rail_exec_badge_test.go#L18` for agent vs. user `railInput` fields).
   - Run targeted Go unit tests for `internal/execjob`, `internal/wsagent`, `internal/wsdashboard` (rail counts, simultaneous agent+user badge rendering without double-counting, own-only user scope, non-badge combined behavior for `r.Active`/`data-bg`/`hoverActivity`/`brainExecJobCount`/`remoteTaskCounts`, collapsed worktree `.wt-rollup-ubn` rollup, `session-hover` user-exec metric and agent breakdown math, inline rename hiding, delta updates, CSS animation & selector contracts), `internal/wsi18n`, and `internal/frontendcontract` on `w5090` via `ws/exec.locked` with explicit `sync_dirs`.
   - Run `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify`, and `python agents-plugin-tool/scripts/generate-package-assets.py --check`.
   - Record `### Result` and report `next: merge` for independent `code-review-lite` and Ready-to-Merge handoff.

### Result (4df25e856f) - 2026-12-14

**Landed** (`18a0bc2465..4df25e856f`):
- `cca8a6ca20` backend: `hostedHUD.userRunning` maintained incrementally in `hudIndexLocked` (OriginUser only) and `Hosted.RunningUserOwners()` (memory-only); `wsagent` optional `userExecJobs` interface, `execState.liveUser` populated in `BindExecJobs`/`ExecJobsChanged` under `exec.mu` without merging web-research counts, plus `Runner.ExecLiveAgentCounts()`/`ExecLiveUserCounts()` (`ExecLiveCounts()` stays combined); `cmd/ws-mcp/dashboard.go` wires `DaemonOptions.HostedAgentExecJobs`/`HostedUserExecJobs` (agent falls back to `HostedExecJobs` when nil). Rail: `railInput`/`RailRow.OwnAgentExecJobs`/`OwnUserExecJobs`; descendant rollup, `SubtreeExecJobs` (amber `.ebn`), `Hover.Execs` and `Hover.OwnExecJobs` are agent-only (`own + desc == Execs`); `Hover.OwnUserExecJobs` added; `OwnExecJobs` stays combined for `r.Active`, `data-bg`, `hoverActivity`, `brainExecJobCount`, `remoteTaskCounts` (`(3852)=a`). Live refresh rides the existing `execRev` bump + `railSource` `reflect.DeepEqual` compare (no new disk I/O).
- `4df25e856f` frontend: green `.ubn` badge (`#i-play`, `data-userexec`, `data-digits`, `aria-hidden` `.d-ubn-sub` `×N`, `js.rail.userexec.count` title/aria-label) after `.ebn` in `rrow`; `session-hover` `.rhc-metric.uexec` metric (`hover.metric.userexec`) with guard; `wtRollup` `.wt-rollup-ubn` summing own user counts with `userExec` in `data-sig`; `railRename` hides `.ebn`/`.ubn`; `dashboard-rail-leads.css` joins `.ubn` into shared layout/digit/narrow-hide selectors with `--wb-ok` and `fill: currentColor; stroke: none`; overlays CSS styles the hover icon; both new keys in all 11 locale tables (en/ko amber copy clarified as agent exec); tests in `hosted_rail_counts_test.go`, `exec_lifecycle_test.go`, `rail_exec_badge_test.go`, `rail_kid_busy_test.go`, `frontend-rail-layout.test.js`, `testdata/rail-worktree-fold.test.cjs`.

**Verification:**
- w5090 (`sync_dirs: agents-plugin-tool, agents-plugin-wsflow`): `go build ./...` + `go vet` (execjob, wsagent, wsdashboard, cmd/ws-mcp, wsi18n) OK; `go test ./internal/execjob ./internal/frontendcontract` ok; `./internal/wsagent -run 'Exec|WebResearch|BgExec'` ok; `./cmd/ws-mcp -run 'Dashboard|Composer|Alarm'` ok; `./internal/wsdashboard -run 'Rail|Hover|ExecJobsChanged|PerfHotfix|RemoteTaskCount|RemoteDirectory|CompanionBrain|SafeStop|CSS|DashboardAssetSource|WtRollup|Rename'` ok (86.98s); leaf `-race` targeted runs + `GOOS=windows go vet` ok.
- `./internal/wsi18n` unfiltered: only `TestEveryUsedKeyIsInTheEnglishTable` fails on pre-existing `js.remote.text.인터랙티브 카드` (`frontend/src/remote-chat/ui-strings.ts`, untouched by this branch); the leaf's `TestOtherTablesHoldEveryEnglishKey|TestPlaceholdersMatchEnglish|TestPluralKeysComeInPairs|TestAllEnglishKeysAreUsed` pass.
- Local: `node frontend/build.mjs --install` exit 0 (0 warnings); `npm --prefix frontend run typecheck` exit 0; `npm --prefix frontend test` 3864 tests, 3861 pass, 3 skipped, 0 fail; rail node tests 36/36 pass; `generate-package-assets.py --check` exit 0.
- Review: `code-review-lite` clean; `code-review-performance:medium` clean with 2 Minor (redundant `maps.Clone` in `userExecCounts`; `.ubn svg` query unguarded like sibling badges in `wtRollup`), left as-is for consistency. `dashboard-rail.js` is 40,811 B of the 40,960 B budget.
- Omitted: unfiltered untagged `./internal/wsagent`, `./cmd/ws-mcp`, `./internal/wsdashboard` sweeps (lead directive + fast-verify policy) and all `-tags browser` suites; no live visual capture (no approved visual reference linked).
