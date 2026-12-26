---
title: "세션 레일 '중단됨' 상태가 활성 서브에이전트·실행 작업을 덮어쓰는 버그 수정"
related:
  261214-bug-compaction-ui-status-indicator: precedent
  261115-feat-ws-dashboard-session-four-state-followups: same-surface
  261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree: same-package
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: eeb5daab5b353b30
sage-review-completeness-reviewed: eeb5daab5b353b30
promoted: 2026-12-26
completed: 2026-12-27
---

# Fix the session rail "stopped" state masking live subagents, exec jobs, and live children

## Background

Owner report (2026-12-26), two symptoms on the dashboard session rail:

- (a) A session with active exec jobs (`>_ x1`) and a running wait clock still showed `중단됨` (`head.stopped`).
- (b) A lead session with a live child/subagent tree (a Codex child plus 4 running Claude grandchildren) showed `중단됨` and **no** 🤖×N subagent badge.

Owner standing direction: the rail's "stopped" label must always yield to genuinely live subagents, background tasks, exec jobs, or live children. It must never mask active work.

Compatibility tier: **T0**. The fix is server-rendered dashboard HTML and the internal view model. There is no wire, store, or MCP contract change (`release-compatibility.md`).

### Verified evidence

The status is computed entirely server-side in Go. No client code patches it: the 8 rail JS/TS files checked contain no status patchers. Three cooperating causes were verified by reading the code. Line numbers are claim evidence only, so find edit sites by the search strings.

1. **Snapshot-derived work is zeroed for stopped rows.** In `railRow` (`agents-plugin-tool/internal/wsdashboard/pageview_rail_row.go#L426-L450`, search `row.Exit == nil && (compacting || lifecycle != SessionStopped) && adapterPresent(snap, now)`), one block sets `Working`, `permission`, `Subagents` (`levelOneRunning`), `runningAgents` (`activeChild`), `BackgroundTasks` (`taskBadgeCounts`), `Approval`, and `Failure`. It is skipped when `lifecycle == SessionStopped && !compacting`. It is also skipped whenever `row.Exit != nil`. `LastTool` is already set outside the block for every row with a snapshot (`pageview_rail_row.go#L428`).
   - `hostExit(reg)` (`pageview_rail_row.go#L272`) returns non-nil for every hosted `HostStopped` registration, and `DeriveSessionLifecycle` (`session_visibility.go#L83`) returns `SessionStopped` only for hosted + `HostStopped` + a non-clean exit reason. So a stopped row always has `Exit != nil`, and dropping only the lifecycle clause would not help. The block must be split.
   - The freshness guard already exists: `adapterPresent(snap, now)` (`pageview_session.go#L289`) is `snap != nil && snap.Adapter != "" && !snap.Stale(now)`.
2. **The template prints `중단됨` unconditionally.** In `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl` the string `{{t "head.stopped"}}` is emitted whenever `.Lifecycle == "stopped"`. Verified occurrences and their bound structs:
   - L683, `rrow` (`RailRow`; called from `rsessions` L662 and `rfold` L670): `{{if and (eq .Lifecycle "stopped") (not .Compacting)}}<span class="rstate">{{t "head.stopped"}}</span>{{end}}`. It sits after the `{{with .Subagents}}<span class="sbn" …>{{icon "robot"}}…` badge and the exec/user-exec/cron badges. That badge is already independent of Lifecycle; it is empty only because cause 1 zeroes `.Subagents`.
   - L673, `hitip` (`RailRow`; `{{template "hitip" .}}` inside `rrow`): `{{else if eq .Lifecycle "stopped"}}{{t "head.stopped"}}` comes before the `.Approval`, `.Working`, `.BackgroundTasks`, and `.Failure` branches; the chain ends in `rail.waiting`.
   - L696, `rhc-pill` (`RailRow`; `{{template "rhc-pill" .}}` in `session-hover` L692, itself called from `rrow`): `{{else if eq .Lifecycle "stopped"}}<span class="rhc-pill end">{{t "head.stopped"}}</span>`, followed by `{{else if .Stopped}}…{{t "hostexit.stopped"}}`. `RailRow.Stopped()` (`pageview_rail_row.go#L608-L613`) is also true for `SessionStopped`, so a row that skips the first branch still lands on the second.
   - L407, `peerrow` binds `PeerRow` (`pageview.go#L500`, via `peer` L446). L612 `srow` binds `IndexRow` (`pageview_conversation.go#L182`, via `r-sessions` L608). L318 `r-head` binds `SessionView` (`pageview.go#L44`). None of these structs carries `OwnExecJobs`, `SubtreeExecJobs`, `BackgroundTasks`, or `Subagents` (`IndexRow` has only `RunningAgents`); they are not rail rows.
3. **Busy/Active propagation is gated on `r.Live`.** `railSetBusy` (`rail_layout.go#L1397-L1411`, search `func railSetBusy`) computes `r.Active = r.Live && (kidActive || … || r.Subagents > 0 || r.runningAgents > 0 || r.BackgroundTasks > 0 || r.OwnExecJobs > 0)` and `r.Busy = r.Active || (r.Live && (kidBusy || r.ExecJobs > 0))`. A stopped parent has `Live == false` (`railRow` receives `reg.Live(now)` at `pageview_rail_build.go#L256` and clears it on archive/pending-deletion at `pageview_rail_row.go#L369`). It therefore never reports Active/Busy for its own exec jobs or for live child rows.

Exec-job inputs (verified in `rail.go#L221-L224`): `OwnExecJobs = owned[reg.ReplyID]`, the session's own running hosted exec jobs from the in-memory `HostedExecJobs` map, filled for every registration regardless of liveness. `ExecJobs = railExecJobs(jobs, reg.Project)` (`pageview_rail_build.go#L62-L64`) is the count of every live job whose root holds the session's project, so it is not session-attributable. `SubtreeExecJobs = OwnAgentExecJobs + DescendantExecJobs` (`pageview_rail_row.go#L411`).

Where the two badges come from:

- `.Subagents` is the row's own 🤖×N chip. It is rendered at `rrow` L683 via `icon "robot"` and `d-sbn-sub`.
- `.KidSubagents` is the aggregate in the child-tokens strip. It is rendered at `rrow` L683, inside `{{with .Children}}<div class="drmeta">…<span class="b-tok sub">{{icon "robot"}}<span>{{$.KidSubagents}}</span>`, and computed by `railKidTokens` (`rail_layout.go#L1468-L1479`). It only renders when `.Children` is non-empty. It uses `1 + max(r.runningAgents, r.Subagents) + nested` per child, so a stopped child's zeroed counters also undercount it.

Nesting (verified): `RailRow.InSessionList()` (`pageview_rail_row.go#L602-L603`) includes `SessionStopped`, so `buildRailView` puts stopped rows in `Sessions`/`wt.Sessions`, not `Ended` (`pageview_rail_build.go#L297-L301`, `#L345-L349`). `railFactsOf` marks them `Live: r.InSessionList()` (`rail_layout.go#L681`). `orderTree` (`rail_layout.go#L1344-L1390`) treats every `*g.live` row as a top-level or nesting row and attaches children to it, then sets `KidBusy` (`railKidBusy`), `KidRunning`/`KidIdle`/`KidSubagents` (`railKidTokens`), and calls `railSetBusy`. A stopped row can therefore be a parent with attached live children.

Stale crashed-host leftovers vs. genuinely live work (the discriminator):

- Snapshot-derived `Subagents`, `runningAgents`, and `BackgroundTasks` require `adapterPresent(snap, now)`. A crashed host's last snapshot goes `Stale`, so its leftovers stay at 0.
- `Working`, `permission`, `Approval`, and `Failure` keep the `Exit == nil` guard. A dead parent is never marked as running a turn.
- Exec jobs come from the in-memory `railInput` counters (`OwnExecJobs`, `SubtreeExecJobs`). Live child rows carry their own registration and snapshot truth.
- Unverified: whether a `SessionStopped` lead's own snapshot stays fresh while its children run depends on which process writes it after the host stops. If it goes stale, the row's own `.Subagents` chip stays 0, and the yield comes from the child-row path (`KidBusy`/`KidRunning`/`Active`) and the `KidSubagents` strip. `261214-refactor-dashboard-rail-snapshot-cache-and-spawn-tree` (ready, line 36) notes that an external `ws-mcp` may keep writing a stopped hosted lead's snapshot, so a fresh snapshot is plausible. Check this against the Owner repro during implementation and record it in the Result.

## Decisions

- (8960) Display priority when `Lifecycle == "stopped"` and live work exists (auto-confirmed, technical). Add `RailRow` helpers next to `Stopped()`/`InSessionList()`:
  - `LiveWork()` (exported because templates call it) = `Active || SubtreeExecJobs > 0 || KidBusy > 0 || KidRunning > 0`. It is evaluated at render time, after `orderTree`/`railSetBusy`. Given (8962), `Active` on a stopped row already covers `Subagents`, `runningAgents`, `BackgroundTasks`, `OwnExecJobs`, and any active attached child.
  - `StoppedLabel()` = `Lifecycle == SessionStopped && !Compacting && !LiveWork()`.
  - Split the `railRow` snapshot block. `Working`, `permission`, `Approval`, and `Failure` stay under `Exit == nil && (compacting || lifecycle != SessionStopped) && adapterPresent`. `Subagents`, `runningAgents`, and `BackgroundTasks` are also derived when `lifecycle == SessionStopped && !compacting && adapterPresent(snap, now)`. `SessionAsleep` stays unchanged, because it is a deliberate sleep.
  - Rejected: dropping only the lifecycle clause, because every stopped row has `Exit != nil` (cause 1). Rejected: deriving counters from a stale snapshot, because crashed-host leftovers would show as live.
- (8961) Template surfaces (auto-confirmed, technical; the bound structs were verified in cause 2). Align only the `RailRow`-bound surfaces `rrow` `rstate`, `hitip`, and `rhc-pill` through the single `StoppedLabel` predicate so they cannot drift. `peerrow` (`PeerRow`), `srow` (`IndexRow`), and `r-head` (`SessionView`) stay unchanged: their structs expose no live-work counters, and they are not the rail.
- (8962) `railSetBusy` for stopped rows (auto-confirmed, technical). Replace `r.Live` in the `Active` expression with `r.railLiveForBusy()` = `r.Live || r.Lifecycle == SessionStopped`. `Working`, `permission`, and `Approval` are already false on stopped rows, and stale snapshots yield `Subagents == 0`, so crashed leftovers cannot make a row active. `OwnExecJobs` was verified to be populated for non-live rows (`rail.go#L222`), so no cap is needed. Intended consequence: a stopped row with live work now carries `data-busy`/`data-active`, so the tray full-idle signal (261122 Result, `frontend-rail-row-signals.test.js:36`) treats a stopped lead with live work as not idle. Update the `railSetBusy` doc comment ("Only a live row is either") to name stopped rows. Descendant-only exec jobs (`SubtreeExecJobs` without `OwnExecJobs`) drop the `중단됨` label through `LiveWork` but leave the row neither Active nor Busy. This asymmetry is deliberate: per 115623bca0, Active excludes exec jobs that are not the row's own.
- (8963) Verification (auto-confirmed, announced: `policy.worker-race-test-scope` (7569)=a, `testing.md`, `rule.unified-test-wait-criteria`). From `agents-plugin-tool`, run targeted `go test ./internal/wsdashboard -run '^(TestRailStoppedLive|TestRailLifecycle|TestRailMarkupKidBusy|TestRailMarkupAvatarBadges|TestRailRowCompacting|TestRailProcesslessRows)'` and `go vet ./internal/wsdashboard`. Use no `-race`, since nothing concurrent changes, and never run unfiltered mega-package `-race`. Tests use no raw sleeps. `dashboard.tmpl` is not a frontend-build output: `generated_assets.go` embeds only compiled TypeScript modules (`generated_assets.go#L15-L19`), so no frontend rebuild is needed.
- (8964) `rhc-pill` fall-through (auto-confirmed, technical). For a `SessionStopped` row with live work, the yield must skip both the `stopped` branch and the following generic `{{else if .Stopped}}…hostexit.stopped` branch. Otherwise it prints a different "stopped" string (cause 2). Guard the `.Stopped` branch with the same predicate (e.g. `{{else if and .Stopped (not (and (eq .Lifecycle "stopped") .LiveWork))}}`). The row then falls through to the existing approval/phase/idle chain. Add no new i18n keys or CSS classes.
- (8965) Worktree-wide exec jobs do not light stopped rows (auto-confirmed, technical). `Busy` becomes `r.Active || (r.Live && (kidBusy || r.ExecJobs > 0)) || (r.railLiveForBusy() && kidBusy)`, so the project-wide `ExecJobs` keeps its `r.Live` guard. `ExecJobs` counts every job under the project root (`pageview_rail_build.go#L62-L64`), so applying it to stopped rows would mark every stopped row in a busy project. Rejected: `r.railLiveForBusy()` in place of `r.Live` everywhere in `Busy`.
- (8966) Hover live part unchanged (auto-confirmed, technical). `sessionHover` marks `HostStopped` rows `Stale` (`pageview_hover.go#L103-L104`), and the `railRowHover` gate (`pageview_rail_row.go#L546`) keeps `h.Children`/`h.Act` off for stopped rows. Both stay as they are, so the hover card stays stale-marked and only its pill follows (8964).
- (8967) Muted styling unchanged (auto-confirmed, technical). `rrow`'s ` stopped` class (`.Stopped`, `pageview_rail_row.go#L608-L613`) and `r-notif-row` L659 keep muting a stopped row's title and harness icon. Only the label yields, which matches the ticket's "do not change CSS or the markup structure" step.

## Prior Decisions

- 261214-bug-compaction-ui-status-indicator (2026-12-14, commit 3c856dafb7): "fix(wsdashboard): render compacting sessions as working, not stopped" — bearing: supports
- 6332a6b79f (2026-11-22, commit): "keep a rail row busy while any snapshot descendant agent runs" — bearing: supports
- ccbec2a967 (2026-11-22, commit): "attributable jobs make the owner active" — bearing: supports
- 115623bca0 (2026-11-22, commit): "Busy keeps its meaning (Active || exec jobs || busy child); Active excludes exec jobs at every depth." — bearing: constrains
- c75a3712c3 (2026-12-04, commit): "Use one active-child predicate (StatusRunning || Holding) for dashboard counts and groups" — bearing: constrains
- 1809708ecf (2026-11-22, commit): "Merge impl/develop/session-stopped-lifecycle into develop … lead screenshot check of the stopped/deleted rail before merge." — bearing: constrains
- 261122-feat-werkschaft-tray-notifications-full-quit (2026-11-22, Result): "The daemon now marks each rail row with `data-busy=\"1\"` while its live session is not fully idle" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | pageview_rail_row.go, rail_layout.go, assets/dashboard.tmpl, new rail_stopped_live_test.go under agents-plugin-tool/internal/wsdashboard |
| scope.surface | internal | RailRow view model and server-rendered rail template inside internal/wsdashboard; no MCP, wire, or store change |
| scope.new_public_symbol | yes | RailRow.LiveWork and RailRow.StoppedLabel are exported for template calls inside an internal package |
| scope.new_type_contract | no | no new types; existing RailRow fields only |
| scope.test_surface | new-files | new rail_stopped_live_test.go; existing rail_lifecycle_test.go:138, rail_test.go:1438 TestRailProcesslessRows, rail_compacting_test.go:86 assert rstate on stopped rows |
| complexity.reuse_points | confirmed | adapterPresent pageview_session.go:289, levelOneRunning, activeChild, taskBadgeCounts, railKidBusy rail_layout.go:1417, railKidTokens rail_layout.go:1468, fixtures in rail_kid_busy_test.go:37,81 |
| complexity.side_effect_risk | moderate | data-busy and data-active feed frontend rail-virtual-groups-dom.ts:198,320,367, workflow-mode-ui-core.ts:376, and the tray full-idle notification signals (frontend-rail-row-signals.test.js:36) |
| risk.correctness | moderate | stale-snapshot and project-wide ExecJobs false positives must stay excluded per (8960) and (8965) |
| risk.fit | low | follows the compaction-over-stopped precedent 3c856dafb7 and the existing Active/Busy semantics |
| risk.test | moderate | three existing tests pin rstate on stopped rows and must stay green alongside the new cases |
| risk.security_or_contract | low | T0 server-rendered HTML only; no wire, store, MCP, or hello change |

## Phases

### Phase 1: Preserve live subagent, exec, and child status on stopped rail rows

Behavior: a `SessionStopped` rail row shows live work, not `중단됨`, whenever genuinely live subagents, background tasks, exec jobs, or live children exist. Otherwise it is unchanged. Deferred: asleep/archived rows, the hover card's live part (8966), non-rail surfaces (8961), and any change to compacting precedence (`TestRailRowCompactingOverridesHostStopped` stays green).

Steps (decisions per (8960)-(8967)):

1. `pageview_rail_row.go` `railRow`: split the snapshot block as in (8960). Stopped rows still get `Working=false`, `Approval=nil`, and `Failure` unset. Keep the `activeChild` loop whole when it moves, including the local `runningNativeAgents` count. That count is read only by the `reg.Hosted && live` SafeStop check, so stopped rows are unaffected, but the two paths must not diverge.
2. Add the `RailRow` helpers `LiveWork()`, `StoppedLabel()`, and the unexported `railLiveForBusy()` next to `Stopped()`/`InSessionList()`.
3. `rail_layout.go` `railSetBusy`: apply (8962) and (8965), and update its doc comment as (8962) states. `railKidBusy` and `railKidTokens` (`KidSubagents`) already read `Subagents`/`runningAgents`, so they correct themselves once step 1 lands. Leave them unchanged.
4. `assets/dashboard.tmpl`: apply (8961) and (8964) to `rrow` `rstate`, `hitip`, and `rhc-pill`. Do not change CSS, i18n, or the markup structure (8967).
5. Tests, in a new file `internal/wsdashboard/rail_stopped_live_test.go`. Reuse the fixtures of `rail_lifecycle_test.go` `TestRailLifecycle` (L46), `rail_kid_busy_test.go` `TestRailMarkupKidBusy`/`TestRailMarkupAvatarBadges` (L37, L81), and `rail_compacting_test.go` (L72). Cases:
   - (i) Stopped parent with live `OwnExecJobs`: no `rstate`/`head.stopped`, `Active == true`, and the row renders `data-busy="1"` (the "main" repro; this pins the tray not-idle effect of (8962)).
   - (ii) Stopped parent with a fresh snapshot (`adapterPresent`) running subagents, plus a linked deep subagent: the `sbn` 🤖 badge renders with the right count and there is no `중단됨` (the "art" repro).
   - (iii) Stopped parent with a live, working child row: `Active`/`Busy` bubble from the child, `KidSubagents` is counted, and there is no `중단됨`.
   - (iv) Stopped parent with a **stale** snapshot (`snap.Stale(now) == true`), 0 own exec jobs, and 0 live children: still `중단됨`, with 0 🤖 and `Active == false`. This is the no-false-positive guard.
   - (v) Stopped parent with no live work but a nonzero project-wide `ExecJobs`: unchanged `중단됨` in `rrow`, `hitip`, and `rhc-pill`, with `Busy == false` (8965).
   - (vi) Stopped parent with live work: `rhc-pill` prints neither `head.stopped` nor `hostexit.stopped` (8964).
   - (vii) Stopped parent with only descendant exec jobs (`DescendantExecJobs > 0`, `OwnExecJobs == 0`, no attached children): no `중단됨`, and `Active == false` (the documented asymmetry in (8962)).
   - Render assertions cover `rrow`, `hitip`, and `rhc-pill`.

Verification boundary: the targeted commands in (8963), with failures reported verbatim.

### Result (cd7e53729c) - 2026-12-27

Landed on `impl/develop/proxy-edge-crib` (`ed51777340`, `f5c6400040`, `14561d8dad`, `572e52ae60`; merged with `develop` `fcbe5ecaed` at `cd7e53729c`):

- `agents-plugin-tool/internal/wsdashboard/pageview_rail_row.go`: added `RailRow.LiveWork()`, `RailRow.StoppedLabel()`, and `railLiveForBusy()`, and split the `railRow` snapshot block so `Working`, `permission`, `Approval`, and `Failure` stay gated on `row.Exit == nil && (compacting || lifecycle != SessionStopped) && adapterPresent(snap, now)`, while `Subagents`, `runningAgents` (with `runningNativeAgents`), and `BackgroundTasks` also derive for non-compacting `SessionStopped` rows when `adapterPresent(snap, now)`. `SessionAsleep`, `railRowHover`, and `Stopped()` remain unchanged.
- `agents-plugin-tool/internal/wsdashboard/rail_layout.go`: updated `railSetBusy` to propagate `Active` and child `kidBusy` onto `SessionStopped` rows via `railLiveForBusy()`, while gating worktree-wide `ExecJobs` on `r.Live && r.Lifecycle != SessionStopped` so project-wide exec jobs never light a stopped row even while its registration heartbeat is still fresh (`Live == true`, e.g. immediately after `child_exited`).
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl`: unified `hitip`, `rrow` `rstate`, and `rhc-pill` through `.StoppedLabel`, adding the `not (and (eq .Lifecycle "stopped") .LiveWork)` guard on the generic `.Stopped` branch in `rhc-pill` so live stopped rows emit neither `head.stopped` nor `hostexit.stopped`. No CSS, i18n, exec-chip, or non-rail template changes.
- `agents-plugin-tool/internal/wsdashboard/rail_stopped_live_test.go`: added deterministic unit and markup tests covering cases (i)–(vii), aged vs fresh heartbeat boundaries, `SessionAsleep` preservation, and `rrow`/`hitip`/`rhc-pill` rendering in `ko` and `en`.

Snapshot freshness verification (Background open question): verified in `internal/wsagent/runner_conversation.go:674`, `internal/wsdashboard/live_hosted.go:243`, `internal/wsagent/runner_conv.go:1114`, and `internal/wslive/snapshot.go:600-603` that an open hosted lead holds its `InProcessLiveSlot` (`KeepAliveInProcess()`) until conversation teardown (`closeSlot`), not host process exit (`HostStopped`), so `snap.InProcessLive` stays true and `adapterPresent(snap, now)` remains true while children update the lead's live state; once the slot closes or an external writer stops heartbeating, `snap.Stale(now)` turns true and leftovers stay zeroed.

Verification on merged head `cd7e53729c` (local Mac, `env -u GOTMPDIR`, no `-race`):
- `(cd agents-plugin-tool/frontend && node build.mjs)` — pass (built 106 bundles in 365ms).
- `env -u GOTMPDIR go vet ./internal/wsdashboard` — pass (0 warnings).
- `env -u GOTMPDIR WS_REQUIRE_FRONTEND_BUILD=1 go test -count=1 -v ./internal/wsdashboard -run '^(TestRailStoppedLive|TestRailLifecycle|TestRailMarkupKidBusy|TestRailMarkupAvatarBadges|TestRailRowCompacting|TestRailProcesslessRows|TestRailBusy|TestRailMarkupBusy|TestBoardJSONGoldenParity|TestCSSClassesDoNotCollideAcrossModules|TestScriptLineStartMetadata)'` — pass (2.901s).
- `env -u GOTMPDIR go test -count=1 ./internal/wstestutil -run '^TestTestwaitRatchet$'` — pass (2.597s).

Decisions and review notes:
- Compatibility tier: T0 (internal dashboard view model and server-rendered template only).
- Decision (8965) refinement: excluded `SessionStopped` explicitly from worktree-wide `ExecJobs` (`r.Live && r.Lifecycle != SessionStopped && r.ExecJobs > 0`) because a newly stopped hosted lead still has `r.Live == true` until `LiveWindow` elapses.
- Review (`lite`: `code-review-lite` + `code-review-performance:medium` over `fcbe5ecaed..cd7e53729c`): both clean, zero Critical/Important, no escalation signal. Note from review: stopped rows with live work now emit `data-busy="1"` / `data-active="1"` (consumed by virtual-group work styling), while `assets/dashboard-companion-stage-signals.js:95,122` still skips `.stopped` rows (pre-existing, out of scope for this Go/template-only change; no tray/companion completion edge change claimed).

## Constraints

- T0 only: no wire, store, MCP, or hello change. Keep forward-tolerant rendering.
- Do not add per-render I/O (`performance.md`); use only already-read snapshot and in-memory counters.
- Out of scope: `peerrow`, `srow`, and `r-head` (8961); the hover live part (8966); asleep/archived rows.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
