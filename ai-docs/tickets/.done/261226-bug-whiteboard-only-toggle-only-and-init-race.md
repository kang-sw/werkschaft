---
title: "화이트보드 전용 모드 암묵적 자동 해제 제거 및 프론트 초기화 레이스 수정"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 4bfc53215326ee2a
sage-review-completeness-reviewed: 4bfc53215326ee2a
promoted: 2026-12-26
completed: 2026-12-26
---

# Remove Implicit Auto-Clear of Whiteboard-Only Mode and Fix Frontend Init/Rev Sync Race

## Background

During live usage, a lead session's persistent whiteboard-only mode (`Record.WhiteboardOnly`) silently turned OFF without the Owner touching the toggle. Code audit traced the defect to an older implicit server rule (`foldWhiteboardOnly` in `agents-plugin-tool/internal/wsagent/whiteboard_only.go`, introduced in `c3aabcfcb5` before the explicit persistent toggle existed): any `User` or `Operator` inbox entry arriving without `whiteboard_first: true` silently flips `Record.WhiteboardOnly` to `false`, persists the change, and bumps `wbOnlyRev` so the UI toggle turns OFF on the next SSE snapshot and every subsequent send goes out unflagged. The same fold also flips the mode ON when any user-origin entry carries `whiteboard_first: true` (`foldWhiteboardOnly`: `WhiteboardFirst` → true, else user-origin → false, else unchanged; user-origin per `userOriginEntry` excludes command, cron, event, interrupt and quota-continuation entries).

In the current codebase, two surfaces can emit unflagged `User`/`Operator` entries unexpectedly:
1. Frontend binding/init race: `wbOnlyOn()` (`internal/wsdashboard/assets/dashboard-whiteboard-only.js`) returns `false` while `wbControls` and `wbFallback` are nulled during `wbReset()` / `wbInit()` / deferred `wbWaitParent()` rebinds, and `wbInit()` constructs `rev: 0` fallback state that `session-controls-live.ts` (`confirm()`) drops once any positive revision is known, while the per-session `LiveOwner` (and its `revision`) is deleted when its last listener unsubscribes, so a `wbReset()` → `wbInit()` rebuild restarts it at revision 0. A send in that window (or from a stale tab or `wsComposerSendPlain`) omits `whiteboard_first` and permanently clears `Record.WhiteboardOnly`.
2. Server-side internal user/operator sends (`runner_operations.go` `Runner.Send` → `sendUser(id, text, true)` → `sendWithSender`, which builds `wsinbox.Entry{Parts, Operator: operator && c.rec.Lead, User: user}`) carry no `WhiteboardFirst` field and silently clear the mode if aimed at a lead. (`wsagent/http.go` builds no `User`/`Operator` entries; its only `whiteboard_first` is the create-lead body field.)

Now that an explicit persistent toggle (`POST /s/<id>/whiteboard-only` with `{whiteboard_only}` / `SetWhiteboardOnly`) owns the mode, implicit message-driven clearing is a trap that lets transient UI races or unflagged sends wipe user intent.

## Decisions

- `(7633)=a` (Owner confirmed 2026-12-26): Remove implicit message-driven auto-clear so `Record.WhiteboardOnly` changes ONLY via the explicit toggle (`PUT {whiteboard_only}` / `SetWhiteboardOnly`) and initial lead creation (`whiteboard_first` at create), and fix the frontend `wbOnlyOn()` / `wbInit` / `rev-0` init-binding race so the UI toggle remains accurately synchronized with server state.
- `(8280)` (Owner confirmed via WB `(7641)=ok` 2026-12-26): Compatibility tier vs `v0.56.2`: **T0** — keep decoding optional `whiteboard_first` on `POST /messages` and keep `Entry.WhiteboardFirst` and `Record.WhiteboardOnly` JSON fields untouched (older clients sending `whiteboard_first` and older daemons ignoring it remain fully compatible; matches `wsdashboard/inbox_routes.go:113-116` and `ai-docs/manuals/release-compatibility.md`).
- `(8281)` (Owner confirmed via WB `(7642)=ok` 2026-12-26): Stop emitting per-message `body.whiteboard_first` from `dashboard-composer-send.js` and derive turn/steer ambient strictly from `c.rec.Lead && c.rec.WhiteboardOnly` (dropping the `whiteboard ||` override in `ambient.go` and deleting message-triggered `setWhiteboardOnly` / `noteSteerWhiteboard` fold calls at `runner_conv_kick_input.go` and `whiteboard_only.go`), keeping `Entry.WhiteboardFirst` decoding for T0 compatibility and verifying `board_sidecar_inputs.go` / `durable_steer.go` continue routing dashboard `User: true` inputs cleanly.
- `(8282)` (Owner confirmed via WB `(7643)=ok` 2026-12-26): Preserve `passive_input` / `whiteboardOnlyAdvisory` clearing on explicit toggle OFF (`setWhiteboardOnlyOp` in `whiteboard_only.go`) and on board updates (`stageWhiteboardNudge`) without letting plain chat messages silently clear the advisory or flip the mode.
- `(8283)` (Owner confirmed via WB `(7644)=ok` 2026-12-26): Fix frontend toggle state resilience across `wbReset` / `wbInit` / `wbWaitParent` (`dashboard-whiteboard-only.js`, `session-controls-live.ts`) by preserving the last-known server value and revision across transient frame/session rebinds instead of resetting to `rev: 0` / `false` fallback until superseded by a higher-rev server snapshot.
- `(8284)` (Owner confirmed via WB `(7645)=ok`, `(7646)=a` 2026-12-26): Standalone single-phase actionable `bug` ticket (`261226-bug-whiteboard-only-toggle-only-and-init-race`), approved for immediate `ready/` promotion.
- `(8450)` (auto-confirmed technical, reviewer autonomous 2026-12-26): Phase 1 pins an observable frontend acceptance condition and leaves the state-holding mechanism (e.g. keeping `LiveOwner` alive across rebinds, a per-session module cache, or `wbReset` keeping `wbFallback`) to the implementer over pinning one now — any mechanism that meets the acceptance test and leaves the pre-router fields on `LiveOwner` intact is valid, and once the server fold is gone the race can only mis-display the toggle, not clear server state.
- `(8451)` (auto-confirmed technical, reviewer autonomous 2026-12-26): Record the older-client behavior change (per-message `whiteboard_first` on `POST /messages` no longer turns lead mode on or off) in the implementation commit's `## AI Context` over adding a separate test or doc surface — `(8280)` already fixes the T0 wire contract.
- **Rejected:**
  - `(7633)=b` (keep implicit per-message auto-clear and only patch frontend init races / server callers) — rejected because a persistent mode with an explicit toggle should never silently turn off from a single unflagged message or stale tab.
  - `(7633)=c` (audit only, leave behavior unchanged) — rejected.
  - Keeping per-message `whiteboard_first` as a one-turn ambient override (`(8281)`) — rejected so `Record.WhiteboardOnly` is the single source of truth.
  - Removing the `whiteboardOnlyAdvisory` nudge mechanism (`(8282)`) — rejected to retain the existing whiteboard nudge contract.
  - Polling the server before every UI render (`(8283)`) — rejected in favor of preserving last-known state/rev without extra round trips.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/)
- **Preserved contracts:**
  - Keep lead-creation `whiteboard_first` initialization (`runner_create_flow.go`, nil defaults true; companion leads forced false) untouched.
  - Keep explicit toggle `POST /s/<id>/whiteboard-only` with required body `{"whiteboard_only": bool}` (`wsdashboard/whiteboard_only_route.go`, wired in `page_routes.go`; this is the route the Decisions cite as `PUT {whiteboard_only}` — the handler accepts POST only and answers 405 otherwise; `runner_operations_control.go` `SetWhiteboardOnly`, `whiteboard_only.go` `setWhiteboardOnlyOp`) untouched.
  - Keep `board_sidecar_settings.go` refusal when enabling sidecar with `WhiteboardOnly == false` intact, and verify all board-sidecar / steer consumers (`board_sidecar_inputs.go`, `whiteboard_only.go` `boardSteerIDs` / `boardUserInputs`, `durable_steer.go`) behave correctly when per-message `whiteboard_first` is absent and `User: true` is set. These gates read `WhiteboardFirst || User` (or `userOriginEntry`), and dashboard `POST /messages` entries always carry `User: true` (`wsdashboard/router_http.go` `messageRequest.entry`); `durable_steer.go` stamps `boardSteerStamp.WhiteboardFirst` from `c.rec.WhiteboardOnly`, not the per-message flag.
  - The whiteboard-only revision machinery in `session-controls-live.ts` is mirrored by an independent pre-router state machine (`confirmPreRouter`, `preRouterRevision`, from `261218-feat-pre-router-session-controls-mode`); whiteboard-only fixes must not regress the pre-router fields sharing `LiveOwner`.
- **Older-client note:** pages or clients that still send `whiteboard_first` on `POST /messages` keep working but no longer change `Record.WhiteboardOnly`; state this in the implementation commit's `## AI Context` (`(8451)`).
- **Test hygiene:** Follow `testing.md` (unified waits, no new ratchet baselines) and `policy.worker-race-test-scope` (targeted `-race` on touched concurrent state tests in `internal/wsagent` / `internal/wsdashboard`, never unfiltered mega-package `-race` without lead sign-off).

## Prior Decisions

- c3aabcfcb5 (2026-11-28, commit): "Record.WhiteboardOnly (omitempty) is now sticky per lead. A user-origin input with WhiteboardFirst sets it; a user-origin input without it clears it; non-user wake inputs leave it alone." — bearing: constrains
- c77b853381 (2026-11-29, commit): "T0 compat: whiteboard_first is an additive optional request field defaulting to false; whiteboard_only is omitempty on State/AgentRecord; the new endpoint is additive" — bearing: supports
- 8cf5ace814 (2026-11-29, commit): "added monotonic in-memory wbOnlyRev on wsagent.conv seeded from UnixMicro (so revisions advance across daemon restarts" — bearing: constrains
- 8cf5ace814 (2026-11-29, commit): "extracted conv.writeRecord and added conv.commitWhiteboardOnly so persistence of the candidate record runs under wmu before mutating c.rec" — bearing: constrains
- f745d1b85f (2026-12-18, commit): "A per-session owner in the shell reconciles versioned delivery mode changes, projects optimistic writes, and releases" — bearing: constrains
- 261218-feat-pre-router-session-controls-mode (2026-12-19, commit 80331d193c): "mirror the existing whiteboard-only optimistic/revision machinery as a fully independent pre-router state machine (separate revision, seq, in-flight count, last page, 404 unsupported hide)" — bearing: constrains
- 085ba27eba (2026-12-18, commit): "Mirror whiteboard-only with an independent live revision seeded at creation/restore and persisted before publish" — bearing: supports
- 261225-bug-wsagent-conv-rec-unsynchronized-read-race (2026-12-25, commit 7ecf1999f0): "Lead rules: c.record() only where c.mu is held on no caller chain" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wsagent whiteboard_only.go, ambient.go, runner_conv_kick_input.go, runner_inbox_steer.go, durable_steer.go; wsdashboard assets dashboard-composer-send.js, dashboard-whiteboard-only.js; frontend/src/lib/session-controls-live.ts; tests |
| scope.surface | cross-module | wsagent server state plus wsdashboard assets plus frontend bundle; POST /messages whiteboard_first becomes a decoded no-op under T0 decision 8280 |
| scope.new_public_symbol | no | scope removes helpers foldWhiteboardOnly, whiteboardOnlyAfter, whiteboardOnlyAfterRecs; no new exported symbol named |
| scope.new_type_contract | no | Entry.WhiteboardFirst and Record.WhiteboardOnly JSON fields kept untouched per decision 8280 |
| scope.test_surface | existing | wsagent/whiteboard_only_test.go, board_sidecar_inputs_test.go, board_sidecar_steer_test.go, wsdashboard/whiteboard_first_test.go, whiteboard_only_route_test.go, testdata/whiteboard-only.test.cjs, frontend/src/lib/session-controls-live.test.ts |
| complexity.reuse_points | confirmed | setWhiteboardOnlyOp and commitWhiteboardOnly in whiteboard_only.go; LiveOwner.confirm and ownerFor in session-controls-live.ts; wbSyncFromServer in dashboard-whiteboard-only.js |
| complexity.side_effect_risk | moderate | removing the fold changes turn and steer ambient directive inputs and the advisory-clear path in setWhiteboardOnly; conv.rec and wbOnlyRev are shared between the conv loop and the HTTP toggle goroutine under conv.mu and wmu |
| risk.correctness | moderate | frontend owner deletion on last unsubscribe resets revision to 0 on wbReset to wbInit rebuild; rev-0 fallback and SSE revision ordering must stay monotonic across frame and session swaps |
| risk.fit | low | decisions 7633 and 8280 to 8284 settle the approach; explicit toggle route and revision machinery already exist and are kept |
| risk.test | moderate | several existing wsagent tests encode the fold rule; whiteboard-only.test.cjs pins the composer send line by source regex; FE changes need a rebuild plus Go-wrapped node suites |
| risk.security_or_contract | moderate | POST /messages whiteboard_first stops changing lead mode, a behavior change for older clients that relied on per-message enabling; wire fields stay T0 per decision 8280 |

## Phases

### Phase 1: Enforce Explicit-Toggle-Only WhiteboardOnly State and Harden Frontend Init/Rev Sync

Remove the implicit per-message `foldWhiteboardOnly` mutation on the server and fix the frontend toggle init/rebind/revision sync race so `Record.WhiteboardOnly` and its dashboard toggle remain rock-solid.

**Scope:**
1. **Backend explicit-toggle-only enforcement (`internal/wsagent/`):**
   - Remove message-triggered fold mutations: the turn-kick `c.setWhiteboardOnly(whiteboardOnlyAfter(c.rec.WhiteboardOnly, inputs))` in `runner_conv_kick_input.go`, and the steer-path `noteSteerWhiteboard` (defined in `whiteboard_only.go`, called from `runner_inbox_steer.go` and `durable_steer.go`). Remove dead `foldWhiteboardOnly` / `whiteboardOnlyAfter` / `whiteboardOnlyAfterRecs` helpers once callers are migrated; `setWhiteboardOnly` and `noteSteerWhiteboard` have no other non-test callers (test callers: `board_sidecar_steer_test.go`, `board_sidecar_inputs_test.go`).
   - Derive turn and steer ambient whiteboard-only directives solely from `c.rec.Lead && c.rec.WhiteboardOnly` (`ambient.go`: `turnInput`'s `c.rec.Lead && (whiteboard || c.rec.WhiteboardOnly)` and `steerWithAmbientDirective`'s `whiteboardOnlyAfterRecs(c.rec.WhiteboardOnly, recs)`), rather than letting per-message `whiteboard_first` override or flip state.
   - Keep `POST /messages` decoding optional `whiteboard_first` into `Entry.WhiteboardFirst` as a T0 compatibility no-op (`wsdashboard/inbox_routes.go` request field, `wsdashboard/router_http.go` `messageRequest.entry`, `wsinbox/inbox.go` `Entry.WhiteboardFirst`, `wsinbox/normalize.go`), keep lead-creation `whiteboard_first` (`runner_create_flow.go`), keep explicit toggle `SetWhiteboardOnly` / `setWhiteboardOnlyOp` (including advisory clearing on explicit toggle OFF), and verify `board_sidecar_inputs.go` and `durable_steer.go` work cleanly when `User: true` arrives with `WhiteboardFirst: false`.
2. **Frontend composer cleanup & init/rev resilience (`internal/wsdashboard/assets/`, `frontend/src/lib/`):**
   - Stop emitting per-message `body.whiteboard_first` from `dashboard-composer-send.js` (`if (typeof wbOnlyOn === "function" && wbOnlyOn()) body.whiteboard_first = true;`). Keep session-creation `whiteboard_first` in `rail.js`, `dashboard-new-session.js` and `frontend/src/lib/claude-import-picker-model.ts`; `wsComposerSendPlain` (`dashboard-composer-pickers.js`) already omits it.
   - Fix `dashboard-whiteboard-only.js` (`wbReset`, `wbInit`, `wbWaitParent`) and `frontend/src/lib/session-controls-live.ts` (`confirm`, revision tracking) so transient frame swaps, session resets, and `rev: 0` fallbacks do not momentarily flip the toggle to `false` or discard newer server revisions until a real server snapshot supersedes them.
   - `dashboard-whiteboard-only.js` is a hand-authored asset (listed in `pages.go` `dashboardScriptFiles`); `session-controls-live.ts` compiles via `frontend/src/session-controls.ts` into the git-ignored generated `session-controls-classic.mjs`. Rebuild with `node build.mjs` (`npm run build` in `agents-plugin-tool/frontend`) per `frontend-authoring.md` if `frontend/src/` is edited.
3. **Tests:**
   - Update existing unit/integration tests that asserted the retired implicit fold rule or the per-message send flag (e.g. `internal/wsagent/whiteboard_only_test.go` — `TestFoldWhiteboardOnly`, `TestTurnInputStickyWhiteboardOnlyAndAdvisory`, `TestSteerWithDirectiveFollowsStickyState`, `TestLANBrowserCanEnableAndClearStickyWhiteboardOnly`; `internal/wsagent/board_sidecar_steer_test.go` and `board_sidecar_inputs_test.go` callers of `setWhiteboardOnly` / `noteSteerWhiteboard`; `internal/wsdashboard/whiteboard_first_test.go`; `internal/wsdashboard/whiteboard_only_route_test.go`; `internal/wsdashboard/testdata/whiteboard-only.test.cjs`, whose source regex pins the composer `body.whiteboard_first = true` line and runs under `TestWhiteboardOnlyClientContracts`; `frontend/src/lib/session-controls-live.test.ts`). `internal/wsdashboard/whiteboard_fold_test.go` holds only `TestWhiteboardToggleRendersOnlyOnACapableSession` (toggle markup rendering).
   - Add targeted regression tests proving:
     - Unflagged `User`, `Operator`, and `Runner.Send` entries never flip `Record.WhiteboardOnly` from `true` to `false` (and flagged `whiteboard_first: true` messages never flip it from `false` to `true`).
     - Explicit `POST /s/<id>/whiteboard-only` (`{whiteboard_only}`) / `SetWhiteboardOnly` toggles ON/OFF, bumps `wbOnlyRev`, persists across compaction/restore, and clears pending advisory on explicit OFF.
     - Board sidecar input routing and durable steer replay continue working when `User: true` arrives without `whiteboard_first`.
     - Frontend `session-controls-live` / `dashboard-whiteboard-only` preserves server state and revision cleanly across `wbReset`/`wbInit`/`rev: 0` rebind sequences without stale-OFF flicker. Acceptance (`(8450)`): after a known server snapshot `{on: true, rev: R > 0}`, a `wbReset` → `wbInit` (and deferred `wbWaitParent`) sequence followed by a rev-0 fallback keeps `wbOnlyOn()` true and the effective revision at least `R` until a server snapshot with revision greater than `R` arrives; the pre-router state on the same `LiveOwner` is unchanged by the sequence.

**Verification:**
- Targeted Go tests (including targeted `-race` on touched `wsagent` / `wsdashboard` state tests): `go test -race -run '^Test.*Whiteboard(Only|First|Fold)|^TestSessionControls|^TestBoardSidecar' ./internal/wsagent ./internal/wsdashboard` plus any touched `internal/mcp` / `internal/wsinbox` tests.
  (`^TestSessionControls` also names `TestSessionControlsBrowser`, which is `//go:build browser` and does not run in this command.)
- Frontend unit tests & build check covering `frontend/src/lib/session-controls-live.test.ts` and `wsdashboard` JS tests (`npm test` runs `node --test` over `src/**/*.test.ts`; `go test ./internal/wsdashboard -run '^TestWhiteboard|^TestRailScript'` runs `TestWhiteboardOnlyClientContracts` → `testdata/whiteboard-only.test.cjs`). The `frontend-authoring.md` gate is `npm run --prefix agents-plugin-tool/frontend verify` (typecheck, test, test:node, contract).

### Result (a006007a6f) - 2026-12-26

**Landed** (`a9e7f931dd..a006007a6f`, plus a ws-provenanced develop merge `533e04da2e` of `148380181f`):
- `15deac9333` backend: removed `foldWhiteboardOnly`, `whiteboardOnlyAfter`, `whiteboardOnlyAfterRecs`, `noteSteerWhiteboard` and the loop-side `setWhiteboardOnly`. Turn and steer ambient (`turnInput(text)`, `steerWithDirective(text)`, `steerWithAmbientDirective(text, directive)`) now read only `c.rec.Lead && c.rec.WhiteboardOnly`. `Record.WhiteboardOnly` changes only via the explicit toggle (`setWhiteboardOnlyOp` / `commitWhiteboardOnly`; explicit OFF still clears the advisory) and lead creation. Kept `userOriginEntry`, `boardSteerIDs` / `boardUserInputs` (`WhiteboardFirst || User`), `stageWhiteboardNudge`, and POST /messages `whiteboard_first` decoding. The wsagent test harness now creates leads with the mode OFF; `whiteboardDefault` keeps the production default for prompt-shape tests.
- `b4137e02fc` frontend: `dashboard-composer-send.js` no longer sends per-message `whiteboard_first`. `session-controls-live.ts` remembers the confirmed (never optimistic) `{on, rev}` for whiteboard and pre-router per released `LiveOwner`, in the shell realm, capped at 32 entries, and seeds a rebuilt owner from it; the composer handle gains `info()`. `dashboard-whiteboard-only.js` keeps a frame-local `wbLast`, tagged by `rid`, across `wbReset` / `wbInit` / `wbWaitParent`, merges each axis by revision, and makes `data-wb-only` follow the effective state. Reset hooks run with the old `rid`; `bindSession` sets the new `rid` before boot hooks run.
- `a006007a6f` review repair: board-sidecar steer fixtures now mirror the composer (`User` / `Steer` without `WhiteboardFirst`) across both the inbox `c.steer()` and the durable steer / `boardSteerStamp` paths. A mutation check (narrowing `boardSteerIDs` to `WhiteboardFirst` only) failed both. Also fixed the review Minors: stale comments, the `ModeInfo` type, and helper reuse.
- Compatibility: **T0** vs v0.56.2, no wire change. Older clients that still send per-message `whiteboard_first` keep working, but it no longer changes lead mode or adds a one-turn directive (recorded in the commit AI Context, per (8451)).

**Verification:**
- `go build ./...` ok.
- `go vet ./internal/wsagent ./internal/wsdashboard ./internal/wsinbox`: 0 warnings.
- `go test -race -count=1 -run '^(Test.*Whiteboard(Only|First|Fold).*|TestSessionControls.*|TestBoardSidecar.*|TestTurnInput.*|TestSteer.*|TestLANBrowser.*|TestSetWhiteboardOnly.*|TestRailScript.*)$' ./internal/wsagent ./internal/wsdashboard` ok on post-merge `533e04da2e`.
- `go test -race -run '^TestBoardSidecar.*$' ./internal/wsagent` ok, plus focused wsagent / wsdashboard / wsinbox selectors on `a006007a6f`.
- `npm run --prefix frontend build` and `npm run --prefix frontend verify` (typecheck, test, test:node, contract) passed with 0 failures on both `533e04da2e` and `a006007a6f`.
- A full non-race `go test ./internal/wsagent` run had only `TestRouterExploreDegeneration*` failures ("holder scan is not complete") under load. These pass with `-count=5` in isolation, and the test file has no whiteboard or lead-harness references.

**Review:** full scope (correctness, fit, test, performance; all `:large`) over `a9e7f931dd..533e04da2e`. Round 1: correctness, fit and performance clean; test had 1 Important (unflagged steer path untested), fixed in `a006007a6f`. Round 2 (test, locked to closing the Round 1 findings) was clean over `a9e7f931dd..a006007a6f`. No escalation signals.
