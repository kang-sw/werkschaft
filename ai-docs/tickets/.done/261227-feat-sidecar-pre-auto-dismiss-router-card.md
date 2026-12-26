---
title: "화이트보드 사이드카(sidecar-pre) 정상 완료 시 보조 응답 카드 자동 닫힘"
related:
  261216-feat-user-message-ephemeral-pre-router: introduced the router stack, its history and the dismissed field reused here
  261222-bug-whiteboard-first-pre-router-explore-admission: sidecar-pre vs sidecar-direct admission contract
  261225-bug-whiteboard-execute-zero-commit-failure-detection: defines when a board execution reports noop or failed; routed executions never promote noop to failed
  261225-feat-erouter-sidecar-escalate-to-lead: card handoff path that already refuses sidecar-pre cards
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: c4ee7ac193f671fe
sage-review-completeness-reviewed: c4ee7ac193f671fe
promoted: 2026-12-27
completed: 2026-12-27
---

# Auto-Dismiss Clean sidecar-pre Cards in Router Stack

## Background

A `sidecar-pre` card shows the board executor's verified report while the same
input and report are forwarded to the Lead. After a clean run the card has nothing
left for the user to act on, yet it stays in the stack until closed by hand.

Baseline: `impl/develop/promote-261227-sidecar-pre-auto-dismiss` at `76aefd3609`.
Line anchors below refer to that commit.

## Decisions

`(9569)=a`, Owner confirmed 2026-12-27 00:02 KST (WB topic
`router-sidecar-card-autodismiss`, panel `p579`):

1. Auto-dismiss ALL cleanly finished `sidecar-pre` cards (`completed` AND `noop`),
   only when all of these hold: the route is `sidecar-pre`; the turn status is
   `done`; `BoardRouteExecution` reports clean completion via a structured boolean
   (never by parsing prose or report text); the checkpoint succeeds (`err == nil`);
   and the forward to the Lead is published (`published == true`). Accepted
   consequence: because `zeroCommitFailureLocked` returns early for routed
   executions (`whiteboard_execute_result.go:210-213`), a `done` `sidecar-pre`
   turn with failed or absent board calls and no recorded refusal reports `noop`
   and auto-dismisses; the input and report still reach the Lead and the card
   remains in history while retained.
2. Keep open: `sidecar-pre` cards with a `partial` or `failed` report status, turn
   errors, timeouts or refusals, checkpoint failures (the Lead receives the stale
   interrupted report) and publish failures; ALL `sidecar-direct` cards (verbatim
   executor answer); ALL Explore (`explore_new` / `explore_reuse`) cards.
3. Running `sidecar-pre` cards stay visible while executing (keeping the up-to-1m
   progress visibility). Then `boardRoute.settle` atomically sets
   `e.card.Dismissed = true` and bumps `h.revision`, guarded by `p.gen == gen`,
   BEFORE `notify` runs.
4. Backend-only wire surface, strict **T0 compatibility** vs `v0.56.2`: reuses the
   existing `dismissed` field; older frontends already honor it; reload cannot
   resurrect the card; the history popover retains it with Restore. No new wire
   field or store schema change.
5. Narrow frontend guard in `frontend/src/router-stack.ts` (`apply()`): skip
   auto-expanding the next older card when the new newest card ID was already
   present in the previous snapshot and no user `update` (e.g. manual X) triggered
   the change. This keeps older collapsed cards from popping open on a
   server-driven auto-dismiss while preserving manual-X behavior. This narrows
   Default Stack Density A (`261216-feat-user-message-ephemeral-pre-router`,
   `(5434)=a`) for server auto-dismiss and cross-tab updates while keeping
   Density A for genuinely new cards, manual X, and initial load (including page
   reload, which expands the newest remaining active card through the first-load
   path).
6. Rejected alternatives:
   - Frontend-only hiding on `sidecar-pre && done`: `card.status` can be `done`
     while the report is `partial` or `failed` (`router_board.go:379-397`), which
     would hide real failures, and a reload would resurrect the card.
   - A new `auto_dismiss` / `empty_handoff` wire field: redundant with `dismissed`.
   - `(9569)` option `b`: auto-dismiss `noop` only and keep `completed` cards open.
   - `(9569)` option `c`: hide `sidecar-pre` even while running unless it errors.

## Constraints

- No new wire field, MCP argument or tool, config key or store schema.
- Compatibility: `v0.56.2` already ships `RouterCard.Dismissed`,
  `SetRouterDismissed`, the `sidecar-pre` route and a router stack that honors
  `dismissed`. This change only sets the existing flag from the server: T0, and no
  `release-compatibility.md` scenario row is warranted. A `v0.56.2` page lacks the
  Decision 5 guard, so it may expand the next older card after an auto-dismiss.
  That is cosmetic.
- Router history is RAM-only and belongs to one open generation
  (`passiveInput.router`, reset in `selectGenLocked`). The no-resurrection
  guarantee covers page reload and stream reconnect. A daemon restart or a new
  generation drops the history as before.
- History keeps its existing bounds (64 visible cards, 1 MiB). A settled
  `sidecar-pre` card is already eviction-eligible, so Restore lasts only while the
  card is retained.
- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`).
- Convention: `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`).
- Convention: `ai-docs/manuals/performance.md` (`agents-plugin-tool/`).
- Convention: `ai-docs/manuals/testing.md` (`agents-plugin-tool/`).
- Convention: `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/frontend/`).
- Convention: `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/frontend/`).
- `ai-docs/manuals/dashboard-style.md` binds only if the work edits
  `internal/wsdashboard/assets/`; no style or markup change is planned.

## Prior Decisions

- 261225-feat-erouter-sidecar-escalate-to-lead (2026-12-25, commit): "Ticket 261225-feat-erouter-sidecar-escalate-to-lead Phase 3 UI, decisions (7696)/(7703); consumes the optional escalation_state string projected by 01ec9ef5ec over the existing GET snapshot" — bearing: supports
- 261225-bug-whiteboard-execute-zero-commit-failure-detection (2026-12-25, commit): "Spine for 261225 Phase 1 (7670/7676/7679): wsagent.TurnResult.ToolFailures (json:\"-\") is read from c.live.st.TurnTelemetry().ToolCallsFailed in finishTurnSettlement on the loop" — bearing: constrains
- 261224-feat-erouter-rich-cards-direct-steer-attachments-and-handoff (2026-12-25, commit): "Refill happens only when status, expansion or answer_html changes; release(row) runs first. Archive previews stay plain text so the history popover never hosts frames." — bearing: constrains
- 261224-feat-erouter-routing-slot-provisional-card (2026-12-25, commit): "Outbox remains transport/watchdog/cancel authority; the stack only renders client-owned slots that survive snapshot refreshes and are dropped on reset()/dispose()." — bearing: constrains
- 33911218b3 (2026-12-23, commit): "Treated initial mount, generation change, and stream reconnect (including same-generation reconnect via routerStack.reconnect() on SSE open) as silent baselines" — bearing: constrains
- b746bcbaa4 (2026-12-20, commit): "Chosen approach: collect touched topics only from committed effects in boardIntentEvidence.observe (item topic moves add both destination Topic and source Before); prepare seals and snapshots under p." — bearing: supports
- 261216-feat-user-message-ephemeral-pre-router (2026-12-17, commit): "Stage a pre-route obligation last so a declined request retains normal delivery. Recover on initial open Lead restoration even with routing disabled." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | `agents-plugin-tool/internal/wsagent/{router_board_contract.go,router_board.go,router_history.go}`, `agents-plugin-tool/internal/mcp/{whiteboard_execute_result.go,whiteboard_router.go}`, `agents-plugin-tool/frontend/src/router-stack.ts`, plus tests |
| scope.surface | cross-module | internal Go interface `wsagent.BoardRouteExecution.Finish` implemented by `mcp.boardRouteExecution`, plus frontend `router-stack.ts` consuming existing `wsdashboard.RouterCard.Dismissed` |
| scope.new_public_symbol | no | modifies existing `BoardRouteExecution.Finish` and unexported `apply()` guard; no new public API or MCP tool |
| scope.new_type_contract | no | reuses existing `RouterCard.Dismissed` (`v0.56.2`) and `SetRouterDismissed` with strict T0 wire/store parity |
| scope.test_surface | existing | `internal/wsagent/router_board*_test.go`, `internal/mcp/whiteboard_{router,execute*}_test.go`, `frontend/src/router-stack.test.ts`, `internal/wsdashboard/router_stack_{asset,browser}_test.go` |
| complexity.reuse_points | confirmed | `SetRouterDismissed`/`withRouter` (`router_history.go#L197-L210`), `boardRoute.settle` (`router_board.go#L379-L412`), `boardExecution.prepare` (`whiteboard_execute_result.go#L295-L302`), `apply()` (`router-stack.ts#L666-L705`) |
| complexity.side_effect_risk | moderate | mutates server `routerHistory` dismissal/revision under `withRouter` lock after forward publication and changes client auto-expand on non-update snapshots including cross-tab updates |
| risk.correctness | moderate | 5-way auto-dismiss gate (`sidecar-pre`, `TurnDone`, clean status, checkpoint `err==nil`, `published==true`), `p.gen==gen` guard, and late-settle preservation of user-restored cards |
| risk.fit | low | extends existing `BoardRouteExecution` (2 implementers: `boardRouteExecution`, `boardRouterSpy`), `withRouter`, and `apply()` without new abstractions or schema |
| risk.test | moderate | requires Go `-race` tests (`TestRouterBoard*`), `internal/mcp` status tests, Node `router-stack.test.ts`, and `-tags browser` `TestRouterStackBrowser` |
| risk.security_or_contract | low | no auth, permission, store, or wire changes; `RouterCard.Dismissed`, `SetRouterDismissed`, `sidecar-pre`, and frontend `dismissed` handling verified present in `v0.56.2` |

## Phases

### Phase 1: Server auto-dismiss and frontend expand guard

Backend (paths under `agents-plugin-tool/internal/`):

- `wsagent/router_board_contract.go`: `BoardRouteExecution.Finish(TurnResult)
  string` returns only the report today. It must also give the runner the
  structured clean-completion boolean. This is an internal Go interface, so its
  exact shape is free. Implementers: `boardRouteExecution` and the test spy
  `boardRouterSpy`.
- `mcp/whiteboard_execute_result.go`, `(*boardExecution).prepare`: the overall
  status is computed here (lines 295-302, initialized to `noop` at lines 239-243)
  as `noop`, `partial`, `failed` or `completed`. Clean means `completed` or
  `noop`. A `done` turn can still yield `partial` or `failed` through a per-key
  error or refusal.
- `mcp/whiteboard_router.go`, `(*boardRouteExecution).Finish`: `sync.Once` caches
  the report, so cache the boolean with it for repeated calls.
- `wsagent/router_board.go`, `(*boardRoute).settle` (from line 379): today a
  `CheckpointRouterForward` error is only logged and publication continues, so the
  outcome must be retained for the dismiss condition. `PublishRouterForward` can
  return `false, nil` (nothing left to publish); that is not `published`. The
  dismiss follows `settleRouter` and a successful publish, and precedes the
  `u.notify` after `b.settle` in `admitBoard`.
- `wsagent/router_history.go`: `SetRouterDismissed` shows the existing flag and
  revision update under `withRouter`. A repeated `settle` must not dismiss again a
  card the user has restored (its checkpoint returns `wsinbox.ErrGone` and nothing
  is published).
- `wsagent/router_escalation.go` already refuses `boardPre` cards; no change.
- `wsdashboard/router.go` and `router_http.go` already carry and accept
  `dismissed`; no change expected.

Frontend:

- `frontend/src/router-stack.ts`, `apply()` (from line 666): the
  `newest && newest.id !== previous?.id` block clears `expanded` and expands the
  newest active card. Add the Decision 5 condition, testing presence against all
  card IDs of the previous snapshot, dismissed ones included. The manual dismiss
  and Restore paths reach `apply()` with `update` set (`mutate` then `pump`).
- Consequence of Decision 5: a dismiss or Restore made in another tab also arrives
  without `update`, so it no longer changes which card is expanded in this tab.
- Regenerate bundles with `node frontend/build.mjs`; do not hand-edit them.

Verification:

- `go test -race -run '^TestRouterBoard' ./internal/wsagent/`, plus targeted
  `internal/mcp` tests for the clean-completion boolean. Note:
  `boardRunnerFixture.settled()` (`internal/wsagent/router_board_test.go:240-247`)
  currently asserts `h.Revision == 2`; a clean `sidecar-pre` settle adds a second
  bump (`Revision == 3`, `Dismissed == true`), so make that expectation specific
  to clean `sidecar-pre` runs while keeping `Revision == 2` and `!Dismissed` on
  direct and failed cases.
- Frontend typecheck and Node tests, including `frontend/src/router-stack.test.ts`.
- `go test ./internal/wsdashboard/ -run '^TestRouterStack'`
  (`router_stack_asset_test.go`), and the headless `TestRouterStackBrowser` with
  `-tags browser` (`router_stack_browser_test.go`), confirming it did not skip.

Required edge coverage:

| Case | Expected |
|---|---|
| `sidecar-pre`, turn `done`, `completed`, checkpoint ok, published | dismissed, revision bumped before notify |
| same with `noop` | dismissed |
| `partial` (including with turn `done`) | stays open |
| `failed`, turn error, timeout or refusal | stays open |
| checkpoint failure | stays open |
| publish failure or nothing published | stays open, including after later recovery publishes it |
| `sidecar-direct`, `explore_new`, `explore_reuse` | stays open |
| running `sidecar-pre` | visible |
| history Restore after auto-dismiss | card returns and stays; a late `settle` does not dismiss it again |
| page reload or reconnect | card stays dismissed |
| server auto-dismiss of the newest card | no older card auto-expands; cards the user expanded stay expanded |
| manual X on the newest card | next older card expands as before |
| genuinely new card | expands as before |

### Result (0e493ce1d9) - 2026-12-27

Landed in `9d0872e19c..0e493ce1d9` across four commits:
- `4fa2813f03` (`refactor(wsagent)`): extended `wsagent.BoardRouteExecution.Finish(TurnResult)` to return `(report string, clean bool)`.
- `243e779eb3` (`feat(mcp)`): added `(*boardExecution).prepareWithClean` returning `clean = turn.Status == TurnDone && (r.Status == "completed" || r.Status == "noop")`, cached inside `sync.Once` in `(*boardRouteExecution).Finish`, with unit tests (`TestBoardRouteExecutionFinishClean`).
- `1094540987` (`feat(wsagent)`): added `(*conv).dismissRouter(gen, id)` under `withRouter` (`p.gen == gen && e != nil && e.card.Status == TurnDone && !e.card.Dismissed`); wired `(*boardRoute).settle` to retain `checkpointErr` and `settled` and dismiss after `published == true` (before `signalInbox` and `u.notify`) only when `settled && b.card.Route == boardPre && result.Status == TurnDone && clean && checkpointErr == nil`. Added `TestRouterBoardPreAutoDismiss`, `TestDismissRouter`, updated legacy/fixture revision assertions, and expanded MCP `TestWhiteboardRouterPre` (`completed`, `noop`, `partial`, `refused`, `failed`, `interrupted`).
- `0e493ce1d9` (`feat(dashboard)`): added Decision 5 guard in `frontend/src/router-stack.ts` `apply()` (`(update || !previousIDs.has(newest.id))`), 4 unit tests in `frontend/src/router-stack.test.ts`, and `autoDismiss` browser scenario in `internal/wsdashboard/testdata/router-stack.browser.cjs`.

Verification (all pass on `0e493ce1d9`):
- `go vet ./internal/wsagent ./internal/mcp ./internal/wsdashboard` (exit 0)
- `go test -race -count=1 -run '^Test(RouterBoard|DismissRouter|RouterHistory)' ./internal/wsagent` on `wsl-build` (PASS, 4.1s)
- `go test -race -count=1 -run '^Test(WhiteboardRouter|WhiteboardSidecarRouter|BoardRouteExecution)' ./internal/mcp` on `wsl-build` (PASS, 22.0s)
- `npm run typecheck`, `npm test` (5491 total: 5488 pass, 0 fail, 3 skipped), `node build.mjs` (generated `.mjs` not tracked)
- `go test -count=1 -run '^Test(RouterStack(Module|MentionScript)|FrontendSourceContract|JSTestwaitRatchet)$' ./internal/wsdashboard ./internal/frontendcontract` (PASS)
- `go test -count=1 -run '^Test(TestwaitRatchet|WindowsTestStaticGuards)$' ./internal/wstestutil` (PASS)
- `WS_REQUIRE_FRONTEND_BUILD=1 go test -tags browser -count=1 -run '^TestRouterStackBrowser$' ./internal/wsdashboard` on `wsl-build` (PASS, 25.5s, did not skip)

Review:
- Completed `full` review (four fresh read-only `:large` lenses: `correctness`, `fit`, `test`, `performance`) over `9d0872e19c..0e493ce1d9` — all four clean (0 Critical, 0 Important; 5 optional Minor notes across fit/correctness/test). Receipts recorded.

Decisions / Compatibility:
- Preserved strict T0 posture vs `v0.56.2` (reuses `RouterCard.Dismissed`, no new wire/store field, no `release-compatibility.md` edit).

