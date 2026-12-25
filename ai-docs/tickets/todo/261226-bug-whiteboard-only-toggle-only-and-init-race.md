---
title: "화이트보드 전용 모드 암묵적 자동 해제 제거 및 프론트 초기화 레이스 수정"
---

# Remove Implicit Auto-Clear of Whiteboard-Only Mode and Fix Frontend Init/Rev Sync Race

## Background

During live usage, a lead session's persistent whiteboard-only mode (`Record.WhiteboardOnly`) silently turned OFF without the Owner touching the toggle. Code audit traced the defect to an older implicit server rule (`foldWhiteboardOnly` in `agents-plugin-tool/internal/wsagent/whiteboard_only.go`, introduced in `c3aabcfcb5` before the explicit persistent toggle existed): any `User` or `Operator` inbox entry arriving without `whiteboard_first: true` silently flips `Record.WhiteboardOnly` to `false`, persists the change, and bumps `wbOnlyRev` so the UI toggle turns OFF on the next SSE snapshot and every subsequent send goes out unflagged.

In the current codebase, two surfaces can emit unflagged `User`/`Operator` entries unexpectedly:
1. Frontend binding/init race: `wbOnlyOn()` (`internal/wsdashboard/assets/dashboard-whiteboard-only.js`) returns `false` while `wbControls` and `wbFallback` are nulled during `wbReset()` / `wbInit()` / deferred `wbWaitParent()` rebinds, and `wbInit()` constructs `rev: 0` fallback state that `session-controls-live.ts` (`confirm()`) drops once any positive revision is known or resets when controls are rebuilt. A send in that window (or from a stale tab or `wsComposerSendPlain`) omits `whiteboard_first` and permanently clears `Record.WhiteboardOnly`.
2. Server-side internal user/operator sends (`wsagent/http.go`, `runner_operations.go` `Runner.Send` / `sendUser` / lead `Operator` entries) carry no `WhiteboardFirst` field and silently clear the mode if aimed at a lead.

Now that an explicit persistent toggle (`PUT {whiteboard_only}` / `SetWhiteboardOnly`) owns the mode, implicit message-driven clearing is a trap that lets transient UI races or unflagged sends wipe user intent.

## Decisions

- `(7633)=a` (Owner confirmed 2026-12-26): Remove implicit message-driven auto-clear so `Record.WhiteboardOnly` changes ONLY via the explicit toggle (`PUT {whiteboard_only}` / `SetWhiteboardOnly`) and initial lead creation (`whiteboard_first` at create), and fix the frontend `wbOnlyOn()` / `wbInit` / `rev-0` init-binding race so the UI toggle remains accurately synchronized with server state.
- **Rejected:**
  - `(7633)=b` (keep implicit per-message auto-clear and only patch frontend init races / server callers) — rejected because a persistent mode with an explicit toggle should never silently turn off from a single unflagged message or stale tab.
  - `(7633)=c` (audit only, leave behavior unchanged) — rejected.

## Open Decision Queue

Last ID: (8284)

- (8280) [open] [announced] Compatibility tier vs `v0.56.2`: T0 — keep decoding optional `whiteboard_first` on `POST /messages` and keep `Entry.WhiteboardFirst` and `Record.WhiteboardOnly` JSON fields untouched (older clients that still send `whiteboard_first` and older daemons that ignore it remain fully compatible; matches `wsdashboard/inbox_routes.go:113-116` and `ai-docs/manuals/release-compatibility.md`).
- (8281) [open] [technical] Stop emitting per-message `body.whiteboard_first` from `dashboard-composer-send.js` and derive turn/steer ambient strictly from `c.rec.Lead && c.rec.WhiteboardOnly` (dropping the `whiteboard ||` override in `ambient.go` and deleting message-triggered `setWhiteboardOnly` / `noteSteerWhiteboard` fold calls at `runner_conv_kick_input.go` and `whiteboard_only.go`) over keeping per-message `whiteboard_first` as a one-turn ambient override — makes `Record.WhiteboardOnly` the single source of truth while keeping `Entry.WhiteboardFirst` decoding for T0 compatibility and verifying `board_sidecar_inputs.go` / `durable_steer.go` continue routing dashboard `User: true` inputs cleanly.
- (8282) [open] [technical] Preserve `passive_input` / `whiteboardOnlyAdvisory` clearing on explicit toggle OFF (`setWhiteboardOnlyOp` in `whiteboard_only.go`) and on board updates (`stageWhiteboardNudge`) without letting plain chat messages silently clear the advisory or flip the mode, over removing the advisory mechanism — retains the existing whiteboard nudge contract cleanly.
- (8283) [open] [technical] Fix frontend toggle state resilience across `wbReset` / `wbInit` / `wbWaitParent` (`dashboard-whiteboard-only.js`, `session-controls-live.ts`) by preserving the last-known server value and revision across transient frame/session rebinds instead of resetting to `rev: 0` / `false` fallback until superseded by a higher-rev server snapshot, over polling the server before every UI render — prevents stale-OFF toggle flicker and rev-0 drops without extra round trips.
- (8284) [open] [announced] Ticket placement: draft as `ai-docs/tickets/todo/261226-bug-whiteboard-only-toggle-only-and-init-race.md` (standalone single-phase actionable `bug` ticket) and promote to `ready/` upon Owner policy approval.

## Constraints

- **Implementation Conventions manuals (read before editing matching paths):**
  - `agents-plugin-tool/internal/`: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`
  - `agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`: `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`
- **Preserved contracts:**
  - Keep lead-creation `whiteboard_first` initialization (`runner_create_flow.go`, nil defaults true; companion leads forced false) untouched.
  - Keep explicit toggle `PUT {whiteboard_only}` (`wsdashboard/whiteboard_only_route.go`, `runner_operations_control.go` `SetWhiteboardOnly`, `whiteboard_only.go` `setWhiteboardOnlyOp`) untouched.
  - Keep `board_sidecar_settings.go` refusal when enabling sidecar with `WhiteboardOnly == false` intact, and verify all board-sidecar / steer consumers (`board_sidecar_inputs.go`, `whiteboard_only.go`, `durable_steer.go`) behave correctly when per-message `whiteboard_first` is absent and `User: true` is set.
- **Test hygiene:** Follow `testing.md` (unified waits, no new ratchet baselines) and `policy.worker-race-test-scope` (targeted `-race` on touched concurrent state tests in `internal/wsagent` / `internal/wsdashboard`, never unfiltered mega-package `-race` without lead sign-off).

## Phases

### Phase 1: Enforce Explicit-Toggle-Only WhiteboardOnly State and Harden Frontend Init/Rev Sync

Remove the implicit per-message `foldWhiteboardOnly` mutation on the server and fix the frontend toggle init/rebind/revision sync race so `Record.WhiteboardOnly` and its dashboard toggle remain rock-solid.

**Scope:**
1. **Backend explicit-toggle-only enforcement (`internal/wsagent/`):**
   - Remove message-triggered `setWhiteboardOnly` / `noteSteerWhiteboard` fold mutations (`runner_conv_kick_input.go`, `whiteboard_only.go`) and remove dead `foldWhiteboardOnly` / `whiteboardOnlyAfter` / `whiteboardOnlyAfterRecs` helpers once callers are migrated.
   - Derive turn and steer ambient whiteboard-only directives solely from `c.rec.Lead && c.rec.WhiteboardOnly` (`ambient.go`), rather than letting per-message `whiteboard_first` override or flip state.
   - Keep `POST /messages` decoding optional `whiteboard_first` into `Entry.WhiteboardFirst` as a T0 compatibility no-op (`wsdashboard/router_http.go`, `wsinbox/inbox.go`), keep lead-creation `whiteboard_first` (`runner_create_flow.go`), keep explicit toggle `SetWhiteboardOnly` / `setWhiteboardOnlyOp` (including advisory clearing on explicit toggle OFF), and verify `board_sidecar_inputs.go` and `durable_steer.go` work cleanly when `User: true` arrives with `WhiteboardFirst: false`.
2. **Frontend composer cleanup & init/rev resilience (`internal/wsdashboard/assets/`, `frontend/src/lib/`):**
   - Stop emitting per-message `body.whiteboard_first` from `dashboard-composer-send.js`.
   - Fix `dashboard-whiteboard-only.js` (`wbReset`, `wbInit`, `wbWaitParent`) and `frontend/src/lib/session-controls-live.ts` (`confirm`, revision tracking) so transient frame swaps, session resets, and `rev: 0` fallbacks do not momentarily flip the toggle to `false` or discard newer server revisions until a real server snapshot supersedes them.
   - Rebuild frontend bundle/assets per `frontend-authoring.md` if `frontend/src/` is edited.
3. **Tests:**
   - Update existing unit/integration tests that asserted the retired implicit fold rule (e.g. `internal/wsagent/whiteboard_only_test.go`, `internal/wsdashboard/whiteboard_fold_test.go`, `internal/wsdashboard/whiteboard_first_test.go`, `internal/wsdashboard/whiteboard_only_route_test.go`, `frontend/src/lib/session-controls-live.test.ts`).
   - Add targeted regression tests proving:
     - Unflagged `User`, `Operator`, and `Runner.Send` entries never flip `Record.WhiteboardOnly` from `true` to `false` (and flagged `whiteboard_first: true` messages never flip it from `false` to `true`).
     - Explicit `PUT {whiteboard_only}` / `SetWhiteboardOnly` toggles ON/OFF, bumps `wbOnlyRev`, persists across compaction/restore, and clears pending advisory on explicit OFF.
     - Board sidecar input routing and durable steer replay continue working when `User: true` arrives without `whiteboard_first`.
     - Frontend `session-controls-live` / `dashboard-whiteboard-only` preserves server state and revision cleanly across `wbReset`/`wbInit`/`rev: 0` rebind sequences without stale-OFF flicker.

**Verification:**
- Targeted Go tests (including targeted `-race` on touched `wsagent` / `wsdashboard` state tests): `go test -race -run '^Test.*Whiteboard(Only|First|Fold)|^TestSessionControls|^TestBoardSidecar' ./internal/wsagent ./internal/wsdashboard` plus any touched `internal/mcp` / `internal/wsinbox` tests.
- Frontend unit tests & build check covering `frontend/src/lib/session-controls-live.test.ts` and `wsdashboard` JS tests (`npm test` / `go test ./internal/wsdashboard -run '^TestWhiteboard|^TestRailScript'`).
