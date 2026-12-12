---
title: "데스크톱 트레이 상주, 네이티브 알림, 완전 종료"
related:
  261121-feat-werkschaft-tauri-shell-return: "Phase 4 adoption decision and desktop shell prerequisite"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e68141beb86ef2a0
sage-review-completeness-reviewed: a1a6eb85ad11f88c
---

# Werkschaft tray residency, native notifications, and full quit

## Background

The owner asks for a simpler desktop lifecycle and notifications:

> tauri 앱 트레이에 숨기기 + tauri 네이티브 알람 등 구현이 가능할까요? 데스크톱 앱을 끄더라도 기본적으로는 트레이로 가게 하고, 트레이에 우클릭했을 때 "닫기"와 "완전 종료(모든 홀더와 데몬 끄기 = 모든 비동기 세션 종료)"가 되게요. 지금 수명이 앱 수명 / 데몬 수명 / 홀더 수명으로 삼중화되어서 좀 혼란스럽긴 한데, 앱 표시 쪽에서는 앱 자체 수명하고 백그라운드 데몬 수명으로 이원화하는 게 개념적으로는 더 다루기 편할 듯합니다.

Owner decision (2084)=a: capture a separate todo ticket now; implement only after `261121-feat-werkschaft-tauri-shell-return` Phase 4's Result records the owner decision adopting Tauri. The phase Result alone is insufficient if it does not adopt Tauri; revisit this ticket if the decision differs.

Evidence at `develop` (pre-cutover Tauri shell, since retired; `agents-plugin-tool/desktop/src/` and `desktop/Cargo.toml` no longer exist, verified by directory listing): `main.rs` intercepted the main window's `CloseRequested` and called `close::request`; `close.rs` checked draft readiness or asked for confirmation before destroying the window (local pages were destroyed directly). Live Electron equivalents: `agents-plugin-tool/desktop/electron/main.cjs#L158-L162` (window `close` hides to the tray via `hideToTray`, L184), `agents-plugin-tool/desktop/electron/close.cjs#L146` (`draftReady`), `#L245` (`draftsSaved`), `#L255` (`fullQuit`), `#L308` (`exit`), `#L336` (`onBeforeQuit`); `agents-plugin-tool/desktop/package.json#L15` pins `electron` 45.3.2. The prerequisite's Phase 2 requires the daemon to survive shell exit and holder identities to survive daemon handoff.

Evidence at `develop`: `agents-plugin-tool/internal/wsdashboard/daemon_http.go#L155-L170` authenticates `/shutdown` and calls `d.Close()` for the daemon; `agents-plugin-tool/internal/wsholder/manager_test.go#L168-L173` documents holders and their children surviving daemon restart. `agents-plugin-tool/internal/wsdashboard/holders.go#L46-L72` exposes an individual holder stop. A search of `agents-plugin-tool` for all-holder shutdown and stop paths found no all-holder stop path. Verify the current baseline again before implementation.

## Decisions

- Owner decisions (2026-11-22 01:08 KST):
  - (2085)=a: Tray "닫기" exits only the desktop app; the daemon and holders continue running. Rejected: stopping the daemon or holders on "닫기".
  - (2086)=a: Window X-close hides the app to the tray. This supersedes the Tauri prerequisite's Phase 1 close behavior and its Phase 4 Windows check for this subsequent feature; Phase 2's daemon-survival requirement remains. Rejected: exiting the app on X-close.
  - (2087)=a: Check for unsent drafts and confirm only on real app exit via "닫기" or "완전 종료", not on hide. Preserve draft recovery and make check or exit failures recoverable. Rejected: prompting on hide.
  - (2088)=a: "완전 종료" confirms only when sessions are running and displays their count. Cancellation leaves the app, daemon and holders running; an incomplete stop must be reported rather than represented as a successful full quit. Rejected: unconditional full-quit confirmation.
  - (2089) confirmed (technical): Add a full-stop route alongside the existing bearer-authenticated `/shutdown`; stop all holders before the daemon and report remaining holders on partial failure. Keep ordinary `/shutdown` and daemon replacement behavior. Establish the directional compatibility tier from evidence; T0 is a proposal, not a settled verdict.
  - (2090)=a, with owner refinement: Notify on a question to the user and on session completion only once the session is fully idle: "정확히는, 모든 자식이나 백그라운드 태스크가 종료되어서 완전 idle이 된 시점이요." Do not notify for each child completion. Use native notifications inside the app without duplicate browser notifications. Rejected: per-child completion notifications and duplicate browser delivery. Superseded in part by (3414)=a/(3415)=a below: the full-idle finish and board-question notifications are retired; native-first, duplicate-free delivery remains.
  - (2091) confirmed (technical): Measure macOS unsigned-app notification permission and Windows portable AppUserModelID in the Phase 4 package build; fall back to browser notifications if either platform's native notification path fails.
  - (2092)=a: Tray left-click restores and focuses the window; on macOS follow menu-bar convention and open the menu. Rejected: leaving the window unrestored on other platforms.
  - (2093)=a: Implement this feature for Tauri only; Electron is slated for retirement and is not updated. Rejected: Electron parity. Superseded by (42)/whiteboard (46)=a below (see (3723)).
- (2142) auto-confirmed (technical): The full-stop route is a new path, `POST /shutdown/all`, bearer-authenticated with the endpoint token exactly like `/shutdown`; the desktop shell already holds that token (`agents-plugin-tool/desktop/electron/daemon-endpoint.cjs#L270-L281`, `Daemon.fullStop`, sends it as a bearer; the retired Tauri `desktop/src/endpoint.rs` did the same). When the running daemon answers 404 (an older daemon without the route), the shell reports that full quit is unsupported by the running daemon and stops nothing, rather than falling back to `/shutdown`. An older daemon actually answers a bearer-only request to the new path with `401 login_required` from its local cookie guard before routing, because its access exemption names only `/shutdown` (`agents-plugin-tool/internal/wsdashboard/localhost_auth.go#L91-L111`, `agents-plugin-tool/internal/wsdashboard/access.go#L123-L139`); the new daemon adds `/shutdown/all` to that exemption, and the shell recognizes the old daemon's `login_required` response (and a 404) as unsupported while still reporting a genuine bearer failure (`unauthorized`) as an authentication error. Both cases stop nothing; tests cover both responses. Rejected: a query flag on `/shutdown`, because an older daemon would ignore the flag, stop only itself and answer success, which (2088) forbids reporting as a full quit; and the browser `localViewer` + `sameOrigin` gate of `POST /holders/<id>/stop`, because the caller is the native shell, not a dashboard page.
- (2143) auto-confirmed (announced): For this feature the owner-confirmed (2089) supersedes 6395b28c6's "without opening a new IPC or HTTP surface", which governed the Tauri shell-return work only; no other new surface is added. Citation: (2089) answer `ok` on the whiteboard, 2026-11-22.
- (2144)=a (owner, design-review gap): The full-quit confirmation counts every holder full quit would stop - agent sessions including children, and terminal holders - and counts a session whose status is unavailable as running. Zero means nothing is lost. Rejected: counting only sessions with an active turn or known background work (an idle live session or a busy terminal would die uncounted); showing separate working and idle counts.
- (2145)=a (owner, design-review gap): Full quit stops the holders and the daemon running at that moment. An MCP client still alive outside the holders may afterwards start a fresh empty daemon through the launcher's normal recovery (`agents-plugin/bin/ws-mcp-launcher.py#L1821-L1887`, `#L2080-L2096`); when the shell observes a successor daemon after the stop, its result says so instead of hiding it. No launcher change. Rejected: keeping the backend stopped until an explicit restart, which changes the shipped launcher's cross-version behavior.
- (2146)=a (owner, design-review gap): For a session whose adapter reports an unknown background-task count (Codex today, `agents-plugin-tool/internal/wsagent/codex_mapper.go#L284-L290`), treat it as fully idle once its turn ended and no ws-known child or background task remains; document that such sessions may alert early. Rejected: requiring a known zero, which would never alert for those sessions. Before alerting, count every ws-known live exec job (`261117-feat-ws-exec-tools`) as well. Apply this fallback wherever an adapter still reports an unknown count, including sessions inside the exec cutover: removing the native shell is not evidence of a known zero (`codex_mapper.go#L284-L290` still emits -1), and agy keeps an advisory-only native subagent path. Retire the fallback for an adapter only when evidence shows its background activity is completely observed.
- Present two user-facing lifecycle tiers: the app and the background daemon. Holders are a daemon implementation detail, not a third user-facing lifetime.
- (42)/whiteboard (46)=a (owner, 2026-12-01; recorded in `261201-feat-ws-electron-055-cutover` Decisions, applied in commit 6a0f8f20f0): after the v0.55 Electron cutover, Phase 4 verifies the packaged Electron shell (`agents-plugin-tool/desktop/electron/`) instead of the retired Tauri shell; Phases 1–3 stay the record of the Tauri implementation. Rejected: dropping Phase 4, or verifying the retired Tauri shell.
- (3414)=a and (3415)=a (owner, 2026-12-10; commit 52a141b173 `fix(dashboard): silence routine idle and board ask notifications`): OS notifications and their fallback toasts fire only for blocking approval waits (`apScan` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-notifications.js`) and explicit `call_user` alerts (`userAlertReceive`, delivered by `deliverOSNotification` in `agents-plugin-tool/frontend/src/user-alert.ts`). Routine full-idle finishes and board questions keep only their rail indicators, as a direct default change with no settings toggle. Client-side filtering only; T0.
- (3582)=a (owner, 2026-12-12, this ticket's Phase 4 revision): Phase 4 drops the retired full-idle event selection and verifies approval and `call_user` notifications with duplicate-free browser fallback, against the live Electron surface. Execution splits by host: Home Mac runs and records the packaged macOS half on `impl/develop/stark-fled-ninth`; the portable Windows half is coordinated with Office PC / ThinkPad, and Phase 4 completes and the ticket moves to `.done/` only after both halves are recorded.
- (3723) auto-confirmed (announced): (2093) is superseded by (42)/whiteboard (46)=a. Citation: `261201-feat-ws-electron-055-cutover` (42) re-targets this Phase 4 "superseding `(2093)=a` in `261122` once this cutover lands", and its Prior Decisions mark (2093) superseded; the cutover landed and commit 6a0f8f20f0 retargeted Phase 4.
- (3724) auto-confirmed (technical): Phase 4 is hand-run packaged verification with recorded evidence over adding tray, full-quit, or notification steps to `agents-plugin-tool/desktop/scripts/smoke-electron.cjs` - OS permission prompts, Notification Center / Action Center display, and AppUserModelID toast attribution are not observable through the script's CDP page inspection, and (2091) asks only for measurement in the package build. Uncertainty: a scripted full-quit check against the smoke run's isolated daemon is feasible, but it is new harness scope.
- (3725)=a (owner, 2026-12-12): Phase 4 records what a click on each native notification kind (`call_user`, approval) does on each platform as non-gating evidence; click routing is not a pass/fail criterion. The Electron bridge, unlike Phase 3's Tauri bridge, has a click callback (`native-bridges.cjs` `DASHBOARD.NOTIFY` `onClick`, commit 91f5c2ff6c): a click reveals the main window and posts `NOTIFY_CLICK` with the notice's `sessionId` and `topic`; `call_user` notices carry both, approval notices from `notifDeliver` carry neither. Rejected: (b) making `call_user` click-to-open a pass/fail check, which widens the owner's pass criteria in (3582)=a; (c) leaving clicks out, which leaves Phase 3's Tauri-era click limit unchecked against the Electron behavior.
- (3726) confirmed (technical): The macOS half's evidence becomes Phase 4's `### Result (<hash>) - <date>`, which names the Windows half as a pending follow-up; the Windows half is appended under it as `#### Edition (<hash>) - <date>`; the ticket stays in `ready/` until that Edition lands, then closes to `.done/`. Rejected: splitting the Windows half into a new Phase 5, because (3582)=a frames one Phase 4 with a host split; holding macOS evidence outside a Result, because ticket conventions give Result evidence and deferred follow-ups a slot, and text kept outside a Result would freeze as plan text. Consequence: once the Result exists, no phase lacks a Result, so the Windows host is dispatched explicitly for the Edition rather than through next-phase routing.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin/, agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Apply `ai-docs/manuals/shipped-surface-boundary.md` for `agents-plugin-tool/`, `ai-docs/manuals/performance.md` for `agents-plugin-tool/`, `ai-docs/manuals/release-compatibility.md` for `agents-plugin-tool/internal/`, and `ai-docs/manuals/ws-mcp.md` if `agents-plugin-tool/internal/mcp/` is touched, per AGENTS.md Implementation Conventions. Select a storage type before adding persisted data; account for interactive file operations and Windows antivirus costs.
- A new route and any other cross-version surface require a directional compatibility verdict backed by old/new readers, writers, and recovery evidence. T0 is only a proposal in (2089); T3 requires explicit owner approval and a minor bump; T4 cannot ship.
- Preserve the existing authenticated and origin boundaries; design and test the authorization, ordering, race and failure semantics of the full-stop route. Test destructive lifecycle operations only against isolated, owned test processes and profiles.

## Prior Decisions

- a53f2ba82 (2026-11-22, commit): "Closing the main window still checks draft recovery and leaves other windows usable." — bearing: constrains
- 6395b28c6 (2026-11-21, commit): "Keep control in the native shell and make the dashboard close-readiness hook optional. Reuse the current daemon and browser recovery contracts without opening a new IPC or HTTP surface." — bearing: superseded for this feature by (2089) and (2143)
- fc9e3677e (2026-11-10, commit): "The stop route is gated by localViewer then sameOrigin, in the system-open route's shape" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 4 (verification) reads agents-plugin-tool/desktop/electron/main.cjs, close.cjs, tray-menu.cjs, notify.cjs, identity.cjs, daemon-endpoint.cjs, native-bridges.cjs, agents-plugin-tool/desktop/scripts/smoke-electron.cjs, package-mac.cjs, package-win.cjs, agents-plugin-tool/internal/wsdashboard/assets/dashboard-notifications.js (`apScan`, `userAlertReceive`), and agents-plugin-tool/frontend/src/user-alert.ts (`deliverOSNotification`, the `call_user` native-then-browser path) |
| scope.surface | internal | Unfinished Phase 4 adds no interface; `POST /shutdown/all` landed in Phase 1 (Result, daemon_http.go) and is called by agents-plugin-tool/desktop/electron/daemon-endpoint.cjs#L270-L281 |
| scope.new_public_symbol | no | none in Phase 4; the route is already shipped |
| scope.new_type_contract | no | none in Phase 4 |
| scope.test_surface | existing | agents-plugin-tool/desktop/test/close.test.cjs, tray-menu.test.cjs, notify.test.cjs, main.test.cjs, identity.test.cjs, packaged-smoke.test.cjs; agents-plugin-tool/desktop/scripts/smoke-electron.cjs (launch, update-verify and layout checks only, no tray, full-quit or notification check); agents-plugin-tool/internal/wsdashboard/testdata/notifications.test.cjs |
| complexity.reuse_points | confirmed | Existing Electron exit controller close.cjs#L178, tray-menu.cjs#L42-L60, notify.cjs#L65-L135, identity.cjs#L9-L10 (APP_ID and AUMID dev.werkschaft.desktop), packaging IDENTITY.bundleId in scripts/package-mac.cjs#L36 |
| complexity.side_effect_risk | high | Packaged full quit stops real holders and the daemon; run only against isolated, owned profiles |
| risk.correctness | moderate | Lifecycle code is implemented and unit-tested; packaged behavior (hide, full quit, successor report) is unmeasured |
| risk.fit | high | Platform notification permission (unsigned macOS, ad-hoc signed via scripts/package-mac.cjs#L75) and portable Windows AUMID are unmeasured |
| risk.test | high | Smoke script does not exercise tray, quit or notification; packaged macOS and Windows runs need hand verification |
| risk.security_or_contract | moderate | No new route in Phase 4; reuses bearer-authenticated /shutdown/all and the pinned-origin notification bridge |

## Phases

The prerequisite is satisfied: its Phase 4 Result (closed in 9c5a761a8) records the owner's Tauri adoption, merged at `1aace4c5e`. Later phases depend on the preceding phase's landed Result.

### Phase 1: Full-stop daemon contract

Implement the authenticated full-stop route: discover and stop all holders before stopping the daemon, and report remaining holders on partial failure. Design for concurrent starts and stop races. Test authorization and origin boundaries, discovery, termination, daemon shutdown, running sessions, races, partial failures and the evidenced directional compatibility tier. Preserve ordinary `/shutdown`, daemon replacement and surviving holders.

### Result (c3c4c1da3) - 2026-11-22

`POST /shutdown/all` takes `/shutdown`'s endpoint bearer and joins its
loopback-only cookie exemption
(`agents-plugin-tool/internal/wsdashboard/daemon_http.go:45,205-238`,
`localhost_auth.go:104`). It calls `wsholder.Manager.StopAll`
(`agents-plugin-tool/internal/wsholder/manager.go:818-922`). StopAll refuses
launches with `ErrStopping` from its call, including a launch queued behind a
running one. A launch already running finishes and its holder is stopped.
Each round rescans the holders directory and stops every holder not yet
tried in parallel, using the protocol stop or the start-time-guarded kill.
The survivors are then read from the directory and the process table, not
from manager memory. The route closes the daemon only when no holder process
remains. That success answers `202 {"shutting_down": true, "stopped": [...],
"remaining": []}`. Otherwise it answers `409` with each remaining holder and
the reason, lifts the launch refusal, and keeps serving. A daemon that is
already stopping answers `503 {"error": "shutting_down"}` and stops nothing.
Plain `/shutdown`, daemon replacement, and holders that outlive an ordinary
stop are unchanged.

- Compatibility T0, by direction. An old caller (the old shell, Electron, an
  `Ensure` drain) still sends only `/shutdown`, which keeps its behavior
  (`daemon_http.go:162-174`, `TestOrdinaryShutdownLeavesTheHolders`). A new
  caller reaching an older daemon is gated: that daemon's exemption names
  only `/shutdown` (`dd73e50ec:agents-plugin-tool/internal/wsdashboard/localhost_auth.go:104`),
  so the guard answers a bearer-only `POST /shutdown/all` with
  `401 {"error":"login_required"}` before routing (`access.go:124-139`,
  `localhost_auth.go:136-148`). Nothing is stopped or written. The new shell
  reports that as unsupported, distinct from the route's own
  `401 unauthorized`. No store or holder protocol changes. Holder exits are
  persisted through the existing `OnExit` path of the individual stop.
- Partial-stop and race semantics: an incomplete stop never closes the
  daemon. A `Close` that begins during StopAll can end the process before it
  answers, so callers treat a lost answer as an incomplete stop.
- Review fix (commit 4caa66a1b): `stopped` lists every holder StopAll tried
  that is not among the survivors. Before, a holder whose process ended but
  whose exit cleanup failed was missing from both lists
  (`TestStopAllCountsAHolderWhoseCleanupFailedAsStopped`).
- Verification: `go test ./internal/wsholder -run StopAll` passes against
  real isolated holders. It covers every holder ended with its running child,
  including unscanned, unattachable, and predecessor holders; a refused
  guarded kill reported remaining; and a running launch stopped while a
  queued one is refused. `go test ./internal/wsdashboard -run
  'FullStop|OrdinaryShutdown|UnexemptMachinePost|Shutdown|NonLoopbackHost|LocalhostAuthExemptions|Holder|LANMode|Guard'`
  passes for bearer, LAN token, non-loopback Host, ordering, 409, 503,
  no-holder-host, and older-daemon response shape cases. The full
  `wsholder` and `wsagent` suites pass. `TestWideExplorerRouting`,
  `TestShellStreamsTheRailAndItsFramesTheirRegions`,
  `TestProxyWhiteboardLinkHasNoLoginCode`, and
  `TestWhiteboardConstructionBeforeDashboardBind` fail identically on base
  `dd73e50ec` in this environment. `ai-docs/manuals/ws-mcp.md` documents the
  route.
- Performance: the full stop reads the holders directory and descriptors
  once per round (at most three) plus once for survivors. It runs only for
  this destructive request, never on an interactive path, and adds no
  persisted data.

### Phase 2: Tray and desktop lifecycle

Build on Phase 1 for Tauri: X hides to tray without a draft prompt; "닫기" exits only the app; "완전 종료" stops holders and daemon. Check unsent drafts on real exit, and confirm full quit only for running sessions, showing their count. Left-click restores and focuses except on macOS, where it opens the menu. Verify hide and restore, both exit actions, draft recovery and check failures, zero and nonzero session counts (agent sessions, children and terminals per (2144)), cancellation, incomplete-stop reporting, the unsupported response of an older daemon per (2142), and the reported successor daemon per (2145) against an isolated daemon; expose only the agreed two user-facing tiers.

### Result (313f2066b) - 2026-11-22

The main window's close button hides it to the tray with no draft check.
The tray menu has Show Werkschaft, Close Werkschaft, and Quit Werkschaft and
Stop the Background (`agents-plugin-tool/desktop/src/tray.rs`). Close exits
only the app and is also what the app menu's, Dock's, or system's quit does.
`ExitRequested` with no code is prevented and routed to Close. The app's own
exits, the updater restart, and the Windows rebuild proceed as before
(`close.rs`, `exit_request`). Both exits run the existing draft-readiness
check and confirm when it fails. A full quit counts every holder
`GET /holders` lists, read with the existing browser credential: agent
sessions, subagent workers, and terminals per (2144). An unreadable count is
never taken as zero. It confirms once, combining count and draft lines, only
when something would be lost. It then posts the full stop, waits for the
daemon to exit, and reports an observed successor daemon before exiting
(2145). Incomplete (409), unsupported (404 or `401 login_required`),
unauthorized, already stopping, and unknown outcomes show what happened and
keep the app open. They release the document and clear the exit flag.
`Connection.closing` stays set throughout, so the shell never restarts the
daemon it is stopping. A left click restores and focuses the window on
Windows and opens the menu on macOS (2092). Labels name only the app and the
background.

- Decisions: the labels are English like the rest of the native shell, which
  has no i18n. macOS keeps its Dock icon while hidden, and Reopen restores
  the window. The tray needs only Tauri's `tray-icon` feature, whose crate
  was already locked.
- Verification: `cargo test --locked --features custom-protocol` passes
  (54 at `43b24a13e`). Its tests cover response classification, bearer-only
  requests after the identity recheck, holder counting, confirmation and
  report wording, exit routing, and tray click mapping. The isolated
  end-to-end run used
  `WERKSCHAFT_E2E_WS_MCP=/tmp/ws-mcp-e2e-new WERKSCHAFT_E2E_OLD_WS_MCP=/tmp/ws-mcp-e2e-old cargo test --locked --features custom-protocol full_stop_e2e -- --ignored --test-threads=1`
  and passed both tests. Each test starts real daemons in a scratch HOME,
  `WS_CACHE_HOME`, `WS_CONFIG_HOME`, and port 0. The new daemon stopped two
  terminal holders and itself, then a successor daemon was observed. A
  daemon built from `dd73e50ec` answered unsupported, and its holder and the
  daemon stayed alive. No test process outlived the run. Clippy reports only
  warnings in untouched code. No GUI was launched; Phase 4 runs the
  packaged app.
- Performance: an exit's identity rechecks read the endpoint file a bounded
  number of times. After the full stop, the endpoint is polled every 200 ms
  only while the daemon no longer answers health, for at most 20 s. Nothing
  is persisted.

### Phase 3: Native notifications

Implement native notifications for user questions and session completion at full idle after all children and background tasks finish. Map native failure to browser fallback without duplicate delivery. Verify questions, child completion while work remains, final idle, a session with an unknown background-task count per (2146), permissions, denied or failed native delivery and fallback.

### Result (05c6888ae) - 2026-11-22

The daemon now marks each rail row with `data-busy="1"` while its live
session is not fully idle (commits 292daa65d, 42fd05cc8). That covers a
working lead, a permission or approval wait, a running subagent, a known
background task, a ws-known exec job, or any busy live child row at any
depth (`agents-plugin-tool/internal/wsdashboard/rail_layout.go:1174`,
`pageview_rail.go:202-227,386-392`). Exec jobs are counted in two ways:
- A hosted session's jobs (`exec.run`, `exec.shell`, and legacy
  `exec.spawn` on a hosted connection) run under `execjob.Hosted`. Each
  carries its owning conversation, so its count lands on the owner's row
  only (`RailRow.OwnExecJobs`; `internal/execjob/hosted.go:120`,
  `internal/wsdashboard/rail.go:133`, `daemon.go:129-134`,
  `cmd/ws-mcp/dashboard.go:170`; commit ccbec2a96).
- A launcher (terminal) session's jobs are counted from the daemon
  process's own live set (`internal/execjob/execjob.go:122,134`), the
  process that hosts the launchers' MCP servers. That set knows only the
  worktree, so each such job counts on every session row in its worktree.

A change in either set wakes the rail stream once from cached inputs
(`daemon_runtime.go:62`, `hosted.go:53`), with no file read and no ticker.
The row also carries `data-active="1"` while it is busy by its own work
(commit 115623bca): everything above, including its own hosted jobs, except
launcher jobs known only by worktree.

The shell page that owns the rail selects three events from each rail read
(`assets/rail.js:585-613`, wired in `assets/dashboard-lifecycle.js:16,79-97,116`):
- the existing approval wait;
- a top-level row's busy-to-idle edge, which is the full-idle finish. It
  counts only when the busy span (consecutive busy reads, including a first
  read) had a `data-active` read (commit ac981dbe6);
- board question IDs new in a row's `data-asks`.

A child that finishes under a busy parent does not notify, because the
parent row stays busy. A session that sat idle while another session's
launcher job kept its worktree busy does not notify when that job ends. A
session whose turn ended while its own job ran notifies when the job ends.
A row's first read and a reconnect's first full rail
only set the baseline. A row that ends, stops, or disappears does not
notify. The viewed session in a visible, focused tab is skipped, as
approvals already were. Tags are `ws-approval:<rid>\n<tool>\n<args>`,
`ws-idle:<rid>:<last-tool ms>[.<n>]` and `ws-ask:<rid>:<sorted ids>`.

Delivery tries the native path first (commit 43b24a13e). The bridge exists
only in the Werkschaft main window's top frame at the pinned origin
(`desktop/src/notify-bridge.js`, `desktop/src/notify.rs:109`). It answers
true only when the OS accepted the notification, or when the same tag is
being shown right now; that in-flight duplicate from another tab is
collapsed (commit 016a608fa). It answers false on refusal, failure,
timeout (10 s), or a transport error. Only on false does the page use the browser
`Notification`, and only when permission is granted. Otherwise it shows a
toast now, or holds it until the tab is visible and drops it once its
condition has ended. Native and browser are never both used.

The macOS path uses `mac-notification-sys` 0.6.15 under the bundle
identifier. The Windows path uses `tauri-winrt-notification` 0.8.1 under the
app identifier as AppUserModelID. Both report failure, which
`tauri-plugin-notification` and `notify-rust` discard. Secondary windows are
marked `werkschaftSecondary` on dashboard load and deliver nothing, so a
WebView2 secondary window cannot add a browser duplicate.

- (2146): a harness that reports an unknown background count (Codex, `-1`)
  reads it as zero, through the existing `taskBadgeCounts` clamp. Such a
  session therefore notifies a finish once its turn ended and no ws-known
  child, background task, or exec job remains. It may notify early while
  unseen background work runs. `RailRow.Busy`'s comment and the desktop
  README say so.
- Compatibility T0, by direction. `data-busy` is an additive attribute on
  the daemon's own page, which older scripts ignore. A new page in an older
  shell, or in a browser, finds no bridge and uses its existing browser and
  toast path. An older page in the new shell never calls the bridge. No
  stored shape changes.
- Review fixes: the shell's 10-minute tag memory dropped a real repeat
  alert, so it now holds a tag only while that tag is shown (016a608fa).
  Worktree-wide exec jobs produced a false finish for a session that was
  idle beside another session's job; `data-active` with the span rule fixes
  that (115623bca, ac981dbe6). The bridge and the finish body cut text by
  code point, so an emoji is never split into a lone surrogate, and bridge
  ids stay unique across pages (016a608fa, 22297992c). The bridge replaces
  a lone surrogate in its input with U+FFFD even where the WebView lacks
  `toWellFormed` (a17dc8f71). Rejected: crediting
  each launcher job to the session that launched it. Launcher exec tools
  carry no session identity, and 261117 owns that surface.
- Develop merges (90e9fb2d1, 023e70b50) brought the exec tools. A hosted
  session's own exec jobs then ran under `execjob.Hosted`, outside the set
  the rail counted, so such a session read idle mid-job. Lead decision
  (important): fix it on this branch, because the merge introduced the
  regression. Hosted jobs now count per owner and make the owner's row
  active. `HostedOptions.OnRunning` wakes the rail when a job is admitted
  and on every end, outside the lock (ccbec2a96). Rejected: deferring to
  261117. Launcher jobs keep the worktree-wide path. A scoped re-review of
  the follow-up found nothing Critical or Important. Two Minors were fixed
  in 05c6888ae. First, the daemon now wakes the rail once after storing the
  hosted jobs, because their Start runs before the store; without the wake,
  a job a predecessor left running stayed unseen until some other wake.
  Second, the observer is now tested across reopens.
- The full-quit count includes exec-job holders, so the confirmation now
  says "running sessions and jobs (agent sessions, subagents, terminals,
  and exec jobs)". The incomplete report says "sessions or jobs", and the
  count is unchanged (db5fbfdcf). The native shell's strings are
  English-only in `desktop/src/close.rs`, and no locale table carries them.
  A row busy only by others' work gets no visual cue; the lead accepted
  that, as the ticket specifies.
- Limits: a session's real finish waits while another session's long
  launcher job keeps its worktree busy, because launcher jobs are not
  credited to the session that launched them. A page against a daemon that never renders
  `data-active` (mixed versions) gives no finish notices. Clicking a native
  notification does not open the session, because the bridge has no click
  callback. Browser notifications and toasts do open
  it. Whether the OS shows a notification is measured in Phase 4: unsigned
  macOS permission and portable Windows AppUserModelID. A notification that
  the OS accepted but then hid (for example under Focus or a disabled app)
  counts as delivered and does not fall back. On macOS the asynchronous send
  may not report a denied permission either; Phase 4 tests with permission
  turned off.
- Review Minors left open, across phases:
  - `desktop/src/close.rs:62`: an exit while the updater holds `closing`
    gives no feedback.
  - The shell waits 150 s for the full stop, but StopAll's worst case can
    run longer. The shell then reports Unknown, and the watcher may restart
    the daemon.
  - No route-level test sends concurrent `/shutdown/all` requests;
    `wsholder` covers the race.
  - The `HostedExecJobs` and `OnRunning` wiring in
    `cmd/ws-mcp/dashboard.go` has no test of its own; the parts it joins
    are tested through `Hosted` and the daemon options.
- Verification: `node testdata/notifications.test.cjs` (Go runner
  `TestNotificationSelectionAndDelivery`) passes. It covers:
  - delivery: native true; native false with permission granted, and with
    permission not granted; native rejection; a throwing bridge; no bridge;
    the secondary window;
  - finishes: one edge notifies once; a child finishes while its parent
    stays busy, then the parent finishes; baseline; a row that ends while
    busy; a span with only a job (silent); active, then job, then idle (one
    notice); the span resetting at idle; first reads; a baseline read
    keeping the span; a 200-code-point emoji bound on the body;
  - questions: new, unchanged, and reopened question IDs;
  - suppression: the viewed session when visible and focused, and when
    hidden;
  - held items, and the parse of the shipped bundle.

  `rail-attention.test.cjs` and `desktop/scripts/test-notify-bridge.cjs`
  (now in the Tauri CI step; covers emoji and lone-surrogate cuts and ids
  across pages) pass. Go tests `TestRailBusy` (busy and active, including
  the rule that launcher jobs never make a row active), `TestRailMarkupBusy`,
  `TestExecJobsChangedReachesTheRailStream`, and
  `TestActiveRootsAndObserverFollowAJobsLifetime` pass. `cargo test --locked
  --features custom-protocol -- --include-ignored` passes 56 at `4caa66a1b`,
  including `a_tag_is_held_only_while_it_is_shown` and both isolated
  full-stop e2e tests against a daemon built from that commit, after the
  rebase onto develop `ad4afa7ed`. The Windows target was type-checked with
  `cargo clippy --target x86_64-pc-windows-msvc` using stub C and rc tools
  (no link). No GUI was launched. The full `wsholder`, `execjob`, `wsi18n`,
  and `wsagent` suites pass. In the full `wsdashboard` and `cmd/ws-mcp`
  suites, only the four tests named in Phase 1 fail, and they fail on base
  too.

  After the develop merges and the follow-up (ccbec2a96, db5fbfdcf,
  05c6888ae), these pass:
  - `go build ./...`, and `go vet` of `cmd/ws-mcp`, `execjob`, and
    `wsdashboard`;
  - the `execjob` (with the new `TestHostedRunningOwnersFollowEachJob`) and
    `wsholder` suites;
  - `cmd/ws-mcp -run 'Exec|Hosted'`;
  - `wsdashboard -run 'Rail|Notification|Busy|ExecJobs|FullStop|Shutdown'`,
    where only the pre-existing
    `TestShellStreamsTheRailAndItsFramesTheirRegions` fails. That subset
    includes the own-hosted-job cases of `TestRailBusy` and
    `TestExecJobsChangedReachesTheRailStream` through `HostedExecJobs`;
  - the three node tests;
  - `cargo test --locked --features custom-protocol`, which passes 56.

  Each of these mutations fails a test: dropping the admit notification,
  dropping it from `endFromExitCopy` or `endFromExit`, dropping
  `OwnExecJobs` from Active, or keying jobs by another id. Headless
  Playwright captures of busy, active, and idle rows (EN and KO, light and
  dark) were taken against a scratch daemon, with no GUI. They are stored,
  untracked, under `ai-docs/assets/captures/261122/tray-rail-busy/`. The
  follow-up changes nothing visible in the rail.
- Performance: the rail render reads the two in-memory job counts once per
  render. Selection is one pass over rows per rail update, in tab memory,
  with no timers. The shell holds only the tags it is showing at that
  moment and persists nothing.

### Phase 4: Packaged macOS and Windows verification

Exercise the shipped Electron shell's lifecycle and notification flow as packaged macOS and Windows builds. Per (42)/whiteboard (46)=a this phase targets `agents-plugin-tool/desktop/electron/` (`main.cjs`, `close.cjs`, `tray-menu.cjs`, `notify.cjs`, and `identity.cjs`, with `daemon-endpoint.cjs` and `native-bridges.cjs`) after the Electron cutover; the completed Phase 1–3 history above remains the record of the original Tauri implementation. It plans no new behavior.

Isolation. Run every check against an isolated profile and cache, so full quit stops only test-owned holders and their daemon, never the host's live background:
- macOS: launch the packaged executable (`Werkschaft.app/Contents/MacOS/Werkschaft`) directly with a temporary `HOME` and `WS_CACHE_HOME`, as `agents-plugin-tool/desktop/scripts/smoke-electron.cjs --app` does. On macOS the profile, and with it the single-instance lock, follows `HOME` (`identity.cjs` `userDataDir`); a Finder or `open` launch does not carry the environment.
- Windows: a temporary `HOME` alone isolates nothing, because the profile follows `LOCALAPPDATA` (`identity.cjs` `userDataDir`). Either create a `portable-data` folder beside the extracted `werkschaft-desktop.exe`, which moves the profile into it and points `WS_CACHE_HOME` into it only when that variable is absent (`identity.cjs` `portableDataDir`, `applyAppIdentity` retains an explicit cache override), or set `HOME`, `USERPROFILE`, `LOCALAPPDATA`, and `WS_CACHE_HOME` as `smoke-electron.cjs` `isolatedEnv` does.
- On either platform, the launch environment's `WS_CACHE_HOME` must be unset (portable route only) or set to the isolated cache; an inherited value points an isolated profile at the live daemon.
- Before any destructive check, confirm that the window under test belongs to the newly launched process, and that the daemon it is connected to is the one named by `<isolated cache>/dashboard/endpoint.json` (the file `smoke-electron.cjs` reads) and serves the dashboard the window shows. A launch that shares a live instance's profile hands off to that instance through the single-instance lock (`main.cjs` `requestSingleInstanceLock`, `second-instance`), and a launch that inherits the live cache reaches the live daemon; either window's full quit would stop the host's real background.
- A hosted agent session inside the isolated profile needs harness credentials supplied on purpose, never by pointing at the live cache or `HOME`.

Identity confounders. The test build carries the live identity: bundle identifier and AppUserModelID are both `dev.werkschaft.desktop` (`identity.cjs` `APP_ID`, `AUMID`), and the NSIS installer writes that AUMID onto its Start Menu shortcut (`installer/bridge.nsi`). Profile isolation does not separate OS-level identity, so each half records:
- any installed or running copy with that identity, and evidence that every live instance was closed during the notification checks (tray Close exits only the app and leaves the live background running);
- the prior notification permission state (macOS) and whether the installer's AUMID shortcut exists (Windows);
- that every OS setting it toggled was restored afterwards.
An earlier macOS grant hides the first-run permission prompt; record it rather than presenting a later run as first-run. If the installer shortcut is present, the portable AUMID result is marked confounded unless it is repeated on a host without that shortcut.

Lifecycle, on each platform:
- the window's close button hides it to the tray with no draft prompt; a tray left-click restores and focuses it on Windows and opens the menu on macOS (2092); Show restores it;
- tray Close runs the draft check and exits only the app; the daemon and holders keep running (2085, 2087). On macOS a quit from the app menu, the Dock, or Cmd+Q is routed to the same Close (`close.cjs` `onBeforeQuit`);
- full quit with no running holders and saved drafts exits without a confirmation; with running holders it confirms once with their count, covering agent sessions, subagents, terminals, and exec jobs (2088, 2144). Cancelling leaves the app, daemon, and holders running; confirming stops the holders, then the daemon;
- after a clean full quit no successor is reported. To exercise the successor report (2145), keep an MCP client outside the holders alive on the isolated `HOME` and cache, so the launcher's normal recovery starts a fresh daemon after the stop; if no successor can be produced, record that as a limitation;
- unsent drafts survive a real exit through draft recovery (2087).

Notifications, per (3414)=a/(3415)=a and (3582)=a: native notifications fire only for blocking approval waits (`apScan`, through `notifDeliver` in `agents-plugin-tool/internal/wsdashboard/assets/dashboard-notifications.js`) and `call_user` alerts (`userAlertReceive`, through `deliverOSNotification` in `agents-plugin-tool/frontend/src/user-alert.ts`). The retired full-idle event selection is not verified. While checking for duplicates, keep no other browser tab or profile open on the isolated daemon: a separate browser runs its own alert path and would add its own notification. On each platform:
- approval: trigger a blocking approval wait in a hosted agent session that is not the session viewed in a visible, focused window (that one is skipped, `notifViewed`). It is shown natively exactly once. When the native path fails or is refused, the page shows one browser notification when permission is granted, else a toast (held until the tab is visible), and never both native and browser;
- `call_user`: trigger normal and alarm alerts while the main window is hidden in the tray or unfocused; OS delivery happens only then (`user-alert.ts`, `unfocusedOrHidden`). It is shown natively exactly once. When the native path fails or is refused, the page shows one browser notification only when permission is granted, and otherwise no OS-level cue; the in-page alert bar fires either way for the claiming page, and its sound plays unless the page's alert sound is muted (`user-alert.ts` `soundEnabled`; record the mute state). It never shows both native and browser;
- induce a native failure where the platform allows it (for example, the app's notifications turned off); if none can be induced, record that as a limitation;
- a session's routine full-idle finish and a new board question raise no OS notification and no toast;
- what a click on each native kind does is recorded as non-gating evidence (3725).

Measure notification permission for the unsigned (ad-hoc signed) macOS app, including a run with the app's notifications turned off, and AppUserModelID attribution (`identity.cjs` `AUMID`) for the portable Windows build (2091). `notify.cjs` counts a show that reports neither `show` nor `failed` within 4 s as shown, so a silently denied macOS notification may not fall back; record what the run observes.

Execution split per (3582)=a:
- Home Mac runs and records the packaged macOS half (`.app`/`.dmg`): every isolation, lifecycle, and notification check above, plus unsigned notification permission, on `impl/develop/stark-fled-ninth`.
- Office PC / ThinkPad runs the portable Windows half (`.zip` with `werkschaft-desktop.exe`): every isolation, lifecycle, and notification check above, plus AppUserModelID attribution.
- Phase 4 is complete, and the ticket moves to `.done/`, only after both halves are recorded (3726). The macOS half writes Phase 4's `### Result`, names the Windows half as pending, and adds a `## Blocked - pending Windows Edition (<date>)` section naming the pending Windows Edition and stating that it bars only routine selection, not the explicit Windows-half dispatch, so routine ticket selection skips the ticket and no worker closes it on finding every phase resulted; the default wrap-up rule of moving a ticket when all phases complete does not apply. The heading avoids the `## Blocked (` prefix, which the sage-review recorder retitles or removes, while ticket selection still matches its `## Blocked` prefix. The Windows host is dispatched explicitly for the Edition; its worker appends a `#### Edition` under that Result, removes the `## Blocked` section, and then closes the ticket.

Verification is by hand on the packaged builds (3724). Each half records the platform and OS version, the build artifact and its version, the source commit of the shell and its bundled daemon, signing state, launch conditions and isolation, the identity confounders above, evidence for each check above, and remaining limitations.

### Result (8e1b9cc77) - 2026-12-12

macOS half only, run on the Home Mac per (3582)=a. The portable Windows half
(Office PC / ThinkPad) is pending. Several macOS checks needed the owner's
hands, a closed live app, or a hosted agent session, so they were not run.
They are listed under Limitations. Nothing in the shell or daemon was changed.

- Platform: macOS 26.6.2 (25G83), Mac15,9, arm64.
- Artifact: `agents-plugin-tool/desktop/target/electron-darwin-arm64/Werkschaft.app`
  and `Werkschaft-darwin-arm64.dmg` (sha256 `39f4fa71f9d5e5c8b334da20b0ceb438474b45d7d05d90fa96fe894f390479e9`).
  Both were built in this worktree inside `ws/exec.locked` with
  `npm run build:package` and a bundled daemon input from
  `assemble-daemon-input.cjs`. Bundle id `dev.werkschaft.desktop`, version
  0.1.0, shellRevision `dca91b578665024e`, Electron 45.3.2.
  `smoke-electron.cjs --app` on the DMG reported ok with `notify.v1` and
  `tray.v1`.
- Source commits: the shell and the bundled daemon were both built from
  `8e1b9cc77`. The daemon reports version `0.55.6-dev`, with
  `source_commit` `dev` because dev builds carry no stamp; its binary sha256
  is `455f9fa65dd17ca98dd1c4ae065dfd25274bf0b2c71313ed0c9d19a0315c2960`.
- Signing: ad-hoc (`codesign` shows `adhoc` and no TeamIdentifier); not
  notarized.
- Launch and isolation: the executable ran directly under `env -i`, passing
  only `PATH`, `HOME=<base>/home`, `WS_CACHE_HOME=<base>/cache`, `TMPDIR`,
  `USER`, `LOGNAME`, `SHELL`, and `LANG`. `<base>` was a fresh temporary
  directory. The flags `--remote-debugging-port` and `--inspect` were added
  so the run could be instrumented. Before every destructive step, four
  checks passed:
  - the main process pid equalled the launched pid;
  - `HOME`, `WS_CACHE_HOME`, and `userData` lay under `<base>`;
  - `<base>/cache/dashboard/endpoint.json` named a daemon running from the
    isolated cache;
  - the page origin matched that endpoint's port.

  There were five launches. The first crashed (SIGBUS in
  `v8::HeapProfiler::QueryObjects`) when the instrumentation called the CDP
  method `Runtime.queryObjects`, which Electron 45's main process does not
  survive. That crash is a harness artifact, not a product finding. A
  main-process recorder logged every `dialog.showMessageBox` call and every
  native `Notification` event. Where noted, a dialog was answered by stub
  rather than by a real modal; the recorder still captured its real
  arguments.
- Identity confounders:
  - Copies with the same bundle id: `~/Applications/Werkschaft.app` (the
    owner's live app, running throughout); the main checkout's Tauri bundles
    under `target/{debug,release}/bundle/macos/`; its
    `target/electron-darwin-arm64/Werkschaft.app` with a mac-updater copy;
    and this worktree's build.
  - The live app was not closed during the notification checks. The owner
    was using it, and the lead forbade touching it. The isolated process saw
    its own `show`/`failed` events, but on-screen banners cannot be
    attributed while the live instance runs.
  - Prior permission: `usernoted` shows earlier deliveries for
    `dev.werkschaft.desktop` (2026-12-09), so no run was first-run.
  - No OS setting was toggled. The Focus state could not be read
    (`Assertions.json` returned EPERM).
- Close button: closing the main window hid it to the tray with no dialog,
  and the app kept running.
- Tray left-click: on darwin the tray has no `click` listeners, so macOS
  opens the context menu on a left-click (2092). The menu holds Show
  Werkschaft, Check for Updates…, Close Werkschaft, and Quit Werkschaft and
  Stop the Background…. No physical menu-bar click was made.
- Show: tray Show restored the window, visible and focused.
- Tray Close with an unsaved draft (a synthetic `wsSettingsRepoDrafts`
  entry): the real native "Close Werkschaft?" sheet (Stay, Close) appeared on
  the revealed window and was dismissed to Stay. The app stayed open.
- Tray Close with drafts saved: the app exited within 1 s with no dialog.
  The daemon and a terminal holder kept running, and a relaunch reattached
  to them (holders 1). A second terminal was opened before the full-quit
  checks below.
- Cmd+Q, app menu, and Dock: `app.quit()`, the `before-quit` path all three
  take, reached `onBeforeQuit`. It showed the same Close dialog (answered
  Stay by stub), and the app stayed open. Clicking the role-`quit` menu item
  from script does nothing on macOS, and no real keystroke or Dock click was
  sent.
- Full quit with two terminal holders:
  - One confirmation appeared, "Quit Werkschaft and stop the background?":
    "2 running sessions and jobs (agent sessions, subagents, terminals, and
    exec jobs) will be stopped with the background." (Cancel, Stop and Quit).
  - Cancel (stub) left the app, the daemon, and both holders running.
  - Stop and Quit (stub) at 14:45:02Z: the daemon logged `full stop: 2
    session(s) stopped`. The holders ended at +5.6 s and +10.3 s. The daemon
    exited and its endpoint was removed at +13.2 s, and the app exited at
    +14.9 s.
  - Only terminals were counted. Agent sessions, subagents, and exec jobs
    were not produced (see Limitations).
- Full quit with no holders and no other client (14:50:13Z): no dialog was
  requested, and the window was never shown or focused. The daemon logged
  `full stop: 0 session(s) stopped`, exited by 14:50:16Z, and removed its
  endpoint. Its launchd job was gone, and the app exited at 14:50:18Z. No
  successor daemon or endpoint appeared in the following 15 s.
- Successor report (2145): an isolated MCP client stayed connected through
  the two-holder full quit. It was the launcher's `serve --stdio` on the
  isolated `HOME` and cache, logged in through `ferrule`. The launcher's
  recovery started a successor daemon, which began listening at
  14:45:38.07Z, 22.6 s after the old daemon exited at 14:45:15.48Z. The
  shell checks for a successor once, 1.5 s after the stop
  (`close.cjs` `SUCCESSOR_DELAY_MS`), so no report was produced. The
  launcher waits at least 3 s after its connection closes before
  reconnecting (`ws-mcp-launcher.py` `recover`,
  `DAEMON_RETRY_POLL_SECONDS`), and may then wait up to 20 s for a swap
  successor before starting one (`ensure_healthy`,
  `DAEMON_SWAP_GRACE_SECONDS`). Either path lands after the 1.5 s probe. The
  launcher's connection-close time was not recorded, so the 22.6 s is not
  split between the two waits. This is an observed gap against (2145): the
  report cannot fire for a launcher-recovered successor. Whether it needs a
  follow-up is for the owner to decide. A re-run was skipped: it would cost
  another foreground run and would miss the same 1.5 s window.
- Drafts across a real exit: localStorage and IndexedDB markers, written
  about 20 ms before tray Close, survived the exit and read back unchanged
  after relaunch. A real session-composer draft was not exercised.
- `call_user` normal (window hidden in the tray, alert sound muted in the
  isolated profile with `ws.userAlert.soundEnabled` = `0`):
  - one native notification fired, with its `show` event after 1 ms; there
    were no browser notifications and no toasts;
  - the in-page alert bar fired;
  - `usernoted` logged delivery to alert, lock screen, and Notification
    Center for `dev.werkschaft.desktop`, plus "Presenting … as none". Banner
    visibility was not confirmed by eye.
- `call_user` alarm: one native notification with critical urgency; the bar
  showed as `.d-ualert-alarm`; no browser notification or toast.
- Induced native failure: a `failed` event was emitted from the harness on
  the real notification. The bridge returned false within 7 ms.
  `Notification.permission` is `denied` in the shell's pages, so the page
  showed no browser notification and no toast, and the alert bar still
  fired. A notification that reported neither event returned true after
  4003 ms, the `notify.cjs` 4 s rule, so it gets no fallback.
- Unsigned permission: with the prior grant, the ad-hoc app needed no
  prompt and delivered natively. The run with notifications turned off in
  System Settings was not done.
- Click (non-gating, (3725)): a `click` emitted on the real `call_user`
  notification revealed and focused the window and navigated it to
  `/s/<reply_id>`. With the synthetic reply id, the plain "unknown session"
  page replaced the shell. No physical banner click was made.
- Focus: each launch shows the window. `close.cjs` `reveal()` shows and
  focuses it before every dialog. Tray Show (`main.cjs` `restoreMain`) and a
  notification click (`native-bridges.cjs` `reveal`) also show and focus it. The
  owner reported focus being stolen during these runs. The final run hid
  the app with `app.hide()` 0.3 s after its window appeared.
- Limitations: these macOS checks remain open and need the owner's hands,
  a closed live app, or deliberately supplied harness credentials:
  - the notification checks with every live instance closed, including a
    visual check of banner and Notification Center attribution;
  - the run with notifications off in System Settings, then restoring the
    setting;
  - in an isolated hosted agent session:
    - an approval wait shown natively once;
    - a routine full-idle finish and a board question raising no OS
      notification or toast;
    - agent-session, subagent, and exec-job holders in the full-quit count;
    - session-composer draft recovery.

    A bare MCP client session creates no rail session, composer, or
    exec-job holder.
  - a physical menu-bar tray click, physical Cmd+Q and Dock Quit, and
    physical clicks on each native kind.

  The successor report gap is described above.

#### Edition (90a35ccc1) - 2026-12-13

This Edition records the macOS owner-present sitting, held 2026-12-12
15:01–15:12Z (2026-12-13 00:01–00:12 KST) on the same `8e1b9cc77` build. It
closes the macOS half.

- Launch: the owner closed the live app (`~/Applications/Werkschaft.app`,
  PID 90231) with its normal Close, which leaves the live background running.
  A read-only check then found no Werkschaft process. The isolated app ran as
  PID 65685 from a fresh `<base>` (`p4mac-sit-5JrwPh`). The identity and
  no-holder checks passed, with the isolated daemon as PID 66024 on port
  53504. The window was hidden to the tray right after launch.
- `call_user` normal, 15:01:41.98Z, "P4 check: normal": one native
  notification, with `show` after 1 ms. No browser notification or toast
  appeared, and the alert bar fired.
- `call_user` alarm, 15:01:47.34Z, "P4 check: alarm": one native
  notification, urgency critical, with `show` after 1 ms. No browser
  notification or toast appeared, and the alarm bar fired.
- The fresh profile had the in-app alert sound at its default, which is on.
- Owner observations: the Dock icon bounced, and the in-page alert sound
  played three times. No banner and no Notification Center entry appeared.
  The owner believes notifications for Werkschaft are turned off in
  Notification Center on this Mac.
- `usernoted`: both notifications were delivered to alert, lock screen, and
  Notification Center, then logged "Presenting … as none (["badge", "sound",
  "alert"])". That matches the owner's per-app setting.
- Teardown, 15:11:59Z: the lead ran a tray full quit on the isolated app. The
  daemon logged `full stop: 0 session(s) stopped`, no confirmation was
  shown, and the app and the isolated daemon exited. No Werkschaft process
  remained. The live daemon (PID 69203, port 29417, started
  2026-12-11T22:38:41Z) kept running.
- Owner decision ((3728)=a, confirmed at the 00:11 KST wrap-up): the
  remaining macOS checks are accepted as recorded limitations:
  - the visual check of banners and Notification Center attribution;
  - clicks on each native kind;
  - the run with notifications turned off in System Settings;
  - the hosted-session checks listed under the Result's Limitations;
  - physical tray, Cmd+Q, and Dock input.
- Successor report (2145) timing gap: the follow-up ticket is
  `261213-bug-full-quit-successor-probe-timing` ((3729)=a).

## Blocked - pending Windows Edition (2026-12-12)

Phase 4's portable Windows half has not run. It belongs to the Office PC /
ThinkPad, with the `.zip` containing `werkschaft-desktop.exe`. That host's
worker appends a `#### Edition` under Phase 4's Result, removes this
section, and closes the ticket (3726). This section bars only routine ticket
selection; it does not bar the explicit Windows-half dispatch. The macOS
half is closed: the owner's decision on the remaining macOS checks is
recorded in the macOS Edition (2026-12-13). Only the Windows portable
Edition remains before the ticket moves to `.done/`.
