---
title: "우상단 서브에이전트 뱃지 호버 카드 마지막 착수(wakeup) 상대 시각 표시"
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: cd0309a76644cd93
sage-review-completeness-reviewed: cd0309a76644cd93
completed: 2026-12-23
---

# Top-right subagent badge hover card last-wakeup relative timestamp

## Background

The dashboard's top-right floating subagent dock (classic Agent-Tree HUD hover card built by `frontend/src/hud-card.ts`, hosted by `internal/wsdashboard/assets/dashboard-hud.js`, styled by `internal/wsdashboard/assets/dashboard-hud-card.css`) currently displays cumulative active duration (e.g., `12s`, `5m 22s`) in the model-details well, but shows no wall-clock recency for when a subagent last woke up or started a turn.

Because `wsagent.Record.TurnStartedAt` is cleared to `0` on turn settlement or failure (`internal/wsagent/active_time.go`) and neither `LastActiveAt` nor a persisted last-wakeup timestamp is projected into `HUDNode`, idle or failed subagent badges (such as 20-minute-old intentionally interrupted workers) look visually identical in recency to fresh failures.

The owner requested adding a live relative last-wakeup / "started N min ago" timestamp in the open right side of the hover card's tag-chip row (`div.v-ident`).

## Decisions

- **(6674) [confirmed: a] Consistent last-wakeup timestamp across all subagent states:** Display the subagent's last wakeup (turn-start) timestamp across every HUD state (running, waiting/idle, holding, permission, failed) as a localized relative time (e.g., Korean `N분 전 착수` / `방금 전 착수`, English `Started Nm ago` / `Started just now`, across all 11 supported locales). Persist a new additive T0 `last_turn_started_at` (epoch ms) field on `wsagent.Record`, stamped whenever a turn starts and never cleared on turn settlement or failure, so it survives completion, failure, and daemon restarts.
  - *Rejected:* Option (b) state-aware label switching (`착수` while running vs. `활동` after settle via `LastActiveAt`) — rejected because label meaning changes across states instead of directly answering when the agent last woke up.
  - *Rejected:* Option (c) running-only bridge of existing `turnStartedAtMs` — rejected because it leaves idle and failed badges blank, failing to solve the settled/failed badge ambiguity shown in the owner's screenshot.
- **(6675) [confirmed: ok] Placement, visual treatment, native-row exclusion, and delivery scope:**
  - Place the timestamp right-aligned (`margin-left: auto`) in the hover card's tag-chip row (`div.v-ident`, alongside playbook/role/authority chips) as a subtle muted caption rather than a competing pill chip.
  - Wrap cleanly onto a second line when long playbook names crowd the `410px` card width instead of clipping or squeezing existing chips.
  - Update live while the hover card remains open (integrating with the existing relative-time ticker) and expose the exact local clock timestamp in the native hover tooltip (`title`).
  - Omit on native (non-hosted) HUD rows, which already display their own absolute `Started / Ended` lifecycle line.
  - Deliver as a standalone T0 feature ticket without a separate visual mockup (placement was explicitly circled by the user).
- **Compatibility Tier: T0 (transparent)** (per `AGENTS.md` `### Compatibility Tiers`; add Scenario Sheet Row 73 in `ai-docs/manuals/release-compatibility.md`):
  - *Pinned pre-feature baseline: `60517203a069`.* Source-backed T0 is limited to authoritative-record preservation: `record.go:459-517` retains unknown top-level members (including `last_turn_started_at`), `record.go:522-547` overlays them on marshal, and `record.go:664-676` writes the full Record. SQLite `runner_meta.go:94-133` marshals the full Record; `wsmeta/records.go:95-178` merges raw JSON deltas. Durable `runner_durable.go:83-114` marshals the full Record into the authoritative private row (`wsmeta/durable_records.go:11-63`). Reopening prioritizes private durable records over common snapshots/files (`runner_startup.go:196-258`). Cross-kind transfers preserve full raw bytes on the destination authority (`runner_durable.go:193-218`, `wsmeta/durable_records.go:100-149`).
  - *Projection boundary:* Baseline `durableHistoryProjection` (`runner_durable.go:120-177`) drops unknown fields and writes a reduced derived history copy, but does not replace the private authority. Baseline `closedSummary.record()` (`runner_closed_cache.go:53-70`) likewise omits unknown fields for presentation; mutations reload full persisted records (`runner_closed_cache.go:121-128,423-503`, `runner_operations.go:1436-1478`, `dead_binding.go:335-350`, `handoff.go:332-380`). The new implementation must copy `LastTurnStartedAt` through both typed projections. No guarantee is claimed for deleted private authority, arbitrary ancient binaries, or old-started turns refreshing an unknown field. Old projections may omit the caption; new reopening recovers the retained stamp from authority without schema/version changes. Implementation verification must exercise this pinned new -> old-authoritative rewrite -> new reopen scenario; historical binaries have not been executed during ticket preparation.
  - *Wire and page-embedded JSON (`wslive.Event`, `wslive.Agent`, `HUDNode`, `.ag-hud-data`):* Strictly additive `omitempty` integer-ms fields; HUD/page JSON uses `lastTurnStartedAtMs`, while existing live-event and Agent fields use names such as `turnStartedAt` (`agents-plugin-tool/internal/wslive/state.go#L117-L121`, `agents-plugin-tool/internal/wslive/snapshot.go#L431-L435`). Older Go and browser consumers ignore unknown fields, and the updated frontend omits the caption when the field is absent or `0`.

- **(6677) [confirmed: b] Truthful legacy fallback:** Use `LastTurnStartedAt`, then positive `TurnStartedAt` only; omit the caption for legacy settled hosted records until a real post-upgrade wakeup. Rejected: approximation via `LastActiveAt` or `CreatedAt`, since settlement and creation do not establish last wakeup.

- **(6713) [technical, auto-confirmed: reviewer autonomous] Cover every genuine new-turn transition:** Include `noteGenuineSteer` (`internal/wsagent/compaction_hardcap.go:221-241`) in the turn-start stamping audit and regression coverage. Preserve timestamps when recovery only restores an existing boundary. Rejected: limiting stamping to the two named checkpoints, because steer-promoted child turns bypass them and would leave a stale wakeup age.
- **(6714) [technical, auto-confirmed: reviewer autonomous] Preserve retained timestamps during finished snapshot seeding:** Carry the retained stamp through `wslive.SeedFinished` and verify restart seeding. Rejected: waiting only for authoritative reprojection, because seeded settled rows must retain their wakeup caption even though open-turn timing stays zero.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

- **Binding manuals (`AGENTS.md` Implementation Conventions):** follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/live-ui-workflow.md`.
- **No extra hot-path I/O:** Piggyback `last_turn_started_at` onto the existing turn-start checkpoint, live event projection, and HUD page snapshot without introducing new disk reads or SQLite queries.
- **11-locale i18n parity:** Every new i18n key added to `en.json` must be translated across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) under `agents-plugin-tool/internal/wsi18n/tables/` and pass `wsi18n` parity and used-key tests.
- **Preserve existing duration display:** Keep the cumulative active duration (`activeSince` / `elapsedMs`) in `div.v-run-foot` unchanged; the wakeup caption in `div.v-ident` is strictly additive and distinct.
- **Out of scope:** Board overview agent popovers (`frontend/src/overview-agents.ts` and `/board/overview-agents`) are a separate surface and untouched by this ticket.

## Prior Decisions

- 261221-feat-subagent-active-time-include-wait-union (2026-12-21, Decisions): "No new UI indicator; reuse existing cumulative active-time display" — bearing: constrains
- 7e266b06 (2026-12-21, commit): "Rejected: adding a new indicator/timer, inferring turn start from shifted display clock/waited union segment" — bearing: constrains
- 261210-feat-context-bar-morph-and-scoped-telemetry (2026-12-11, Result): "Only the TypeScript hud-card.ts card does." — bearing: supports
- 261209-feat-agent-hud-hover-card-rework-and-playbook-meta (2026-12-09, commit): "close HUD hover card rework and playbook meta ticket" — bearing: supports
- 406598e2 (2026-12-09, commit): "Card logic lives in a TS module (cardModel/chipsModel pure + fill DOM) instead of growing dashboard-hud.js" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/, internal/wslive/, internal/wsdashboard/, frontend/src/hud-card.ts, internal/wsi18n/tables/ |
| scope.surface | cross-module | Record to State to wslive.Event/Agent to HUDNode to CardNode |
| scope.new_public_symbol | yes | exported LastTurnStartedAt and HUDNode.LastTurnStartedAtMs fields |
| scope.new_type_contract | yes | additive persisted epoch-ms field and HUD JSON timestamp |
| scope.test_surface | existing | frontend/src/hud-card.test.ts; internal/wsdashboard/pageview_hud_test.go; hud_card_browser_test.go |
| complexity.reuse_points | confirmed | existing turn checkpoints, fmtTime in assets/dashboard.js#L255-L294 and dashboard-ticks.js |
| complexity.side_effect_risk | moderate | persisted checkpoint and live projections span multiple lifecycle paths |
| risk.correctness | moderate | timestamp must survive settlement, reconstruction, and restart |
| risk.fit | moderate | identity row is chip-gated today; caption must wrap at 410px |
| risk.test | moderate | persistence, projection, locale and browser checks required |
| risk.security_or_contract | moderate | additive persisted field requires old-writer retention verification |

## Phases

### Phase 1: Persist, project, and render last-wakeup relative timestamp on HUD hover card

#### Backend persistence and HUD projection

- Add `LastTurnStartedAt int64` (`json:"last_turn_started_at,omitempty"`) to `wsagent.Record` (`internal/wsagent/record.go`), stamped alongside `rec.TurnStartedAt = startedAt` at the ordinary turn-start checkpoint (`agents-plugin-tool/internal/wsagent/runner_conv_input.go#L1222-L1244`) and in `setPromptBoundary` (`agents-plugin-tool/internal/wsagent/runner_process.go#L40-L48`, called by the held/durable acceptance path at `runner_conv_input.go#L1112` and standalone prompt path at `runner_process.go#L93`) on both initial turn start and subsequent `mailbox.send` follow-up wakeups. Audit all genuine new-turn transitions, including `noteGenuineSteer` in `internal/wsagent/compaction_hardcap.go:221-241`, and stamp the actual opened turn boundary there as well; recovery that only restores an existing boundary preserves its timestamp. Never clear `LastTurnStartedAt` in `clearActiveTurn` (`internal/wsagent/active_time.go`).
- Preserve and propagate `LastTurnStartedAt` ungated by active-turn / running status through:
  - `closedSummary.record()` (`internal/wsagent/runner_closed_cache.go`)
  - `durableHistoryProjection()` (`internal/wsagent/runner_durable.go`)
  - `wsagent.State` (`internal/wsagent/runner_state.go` including `closedState`, and `internal/wsagent/runner_conv_state.go` without the `c.turn && TurnOpen` gate)
  - `SpawnAgentEvent` (`internal/wsagent/spawn_live.go`, ungated by `StatusRunning`) -> `wslive.Event` (`internal/wslive/state.go`) -> live projection row and `wslive.Agent` (`internal/wslive/state_projection.go`, `internal/wslive/snapshot.go`)
  - `wslive.SeedFinished` (`internal/wslive/state_projection.go:492-536`): copy the retained timestamp from finished snapshots independently of open-turn timing, which remains zero until authoritative reprojection.
  - `HUDNode.LastTurnStartedAtMs` (`json:"lastTurnStartedAtMs,omitempty"`, `internal/wsdashboard/pageview_hud.go`).
- Pre-upgrade / legacy record fallback: when projecting `HUDNode.LastTurnStartedAtMs` for a hosted row whose `LastTurnStartedAt == 0`, fall back to positive `TurnStartedAt` only, per (6677). Omit (`0`) when both are absent or for native rows (`n.native`); never infer wakeup from `LastActiveAt` or `CreatedAt`.
- Record the T0 verdict as Scenario Sheet Row 73 in `ai-docs/manuals/release-compatibility.md`.

#### Frontend HUD bridge, hover card, styling, and i18n

- Bridge `lastTurnStartedAtMs` from `.ag-hud-data` into `entry.data` in `internal/wsdashboard/assets/dashboard-hud.js` (`hudUpdateNode`) and add `lastTurnStartedAtMs?: number` to `CardNode` in `frontend/src/hud-card.ts`.
- Add localized hover-card wakeup label key(s) in all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (e.g., Korean `{0} 착수` producing `5분 전 착수` / `방금 전 착수`, English `Started {0}` producing `Started 5m ago` / `Started just now`, and natural equivalents across all remaining locales).
- Render the muted relative-time caption in `div.v-ident` (`frontend/src/hud-card.ts`, `internal/wsdashboard/assets/dashboard-hud-card.css`; the identity row currently exists only when `m.chips` is present at `agents-plugin-tool/frontend/src/hud-card.ts#L232-L255`) right-aligned (`margin-left: auto; flex: none`), wrapping cleanly to a second line when chips fill the `410px` card width, omitted when `lastTurnStartedAtMs` is absent/`0` or on native rows.
- Wire the embedded `<time>` element through the existing `fmtTime` (`relago`) and `dashboard-ticks.js` 1s ticker path so the relative age refreshes live while hovered and shows the exact local timestamp via its native tooltip (`title`).
- Rebuild and sync embedded frontend assets (`node frontend/build.mjs --install` and package-asset generation parity).

#### Verification

- Go unit/projection tests:
  - `internal/wsagent`: `LastTurnStartedAt` stamped on initial turn, overwritten on follow-up wakeup and genuine steer-promoted new child turns, preserved when recovery restores an existing boundary, preserved across turn settlement/failure, preserved through `closedSummary.record()`, `durableHistoryProjection()`, and `Record` JSON/SQLite round-trip unknown-field retention.
  - `internal/wslive`: `LastTurnStartedAt` survives `Event -> row -> Agent` projection for both running and settled hosted children; `SeedFinished` restart-seeding retains the timestamp for settled rows without restoring open-turn timing.
  - `internal/wsdashboard`: `pageview_hud_test.go` / `pageview_holding_test.go` verify `lastTurnStartedAtMs` projection for running and settled rows, pre-upgrade positive `TurnStartedAt` fallback, omission for settled legacy rows even when `LastActiveAt`/`CreatedAt` exist, and omission on native rows.
  - `internal/wsi18n`: all 11-locale parity and used-key tests pass.
- Frontend and contract checks (fast-verify first per `ai-docs/manuals/frontend-authoring.md`):
  - `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, package-asset generation check, `internal/frontendcontract`.
  - `frontend/src/hud-card.test.ts`: renders right-aligned wakeup caption for running/idle/failed hosted rows, omits for native or missing timestamp, preserves existing chips and cumulative duration.
  - Targeted browser test (`internal/wsdashboard/testdata/hud-card.browser.cjs` / `go test -tags browser -run TestHUDCard ./internal/wsdashboard`): verify right-aligned placement in `div.v-ident`, localized relative caption, native exact-time tooltip, and non-overlapping wrap with long playbook names.

### Result (bc45a403) - 2026-12-23

- **Landed (`7ee914ba`, `bc45a403`):**
  - Added additive T0 `LastTurnStartedAt int64` (`json:"last_turn_started_at,omitempty"`) on `wsagent.Record`, stamped on every genuine turn start (`setPromptBoundary`, ordinary `runner_conv_input.go`, `durable_turn.go`, `unanswered_continuation.go`, `beginTurn` opening a task, and `noteGenuineSteer` turn promotion), untouched by `clearActiveTurn` and `clearAgyInternalPrompt`, and preserved across boundary-restoring recoveries (`account_slots.go`, `runner_acp_recovery.go`, `native_session_recovery.go`).
  - Propagated `LastTurnStartedAt` ungated by active/running status through `closedSummary.record()`, `durableHistoryProjection()`, `wsagent.State` (`closedState` and `runner_conv_state.go`), `SpawnAgentEvent`, `wslive.Event` / `wslive.Agent` / `wslive.SeedFinished`, and `HUDNode.LastTurnStartedAtMs` (`json:"lastTurnStartedAtMs,omitempty"`) with truthful pre-upgrade fallback (`LastTurnStartedAt`, else positive `TurnStartedAt`, never `LastActiveAt`/`CreatedAt`, omitted on native rows).
  - Recorded T0 compatibility verdict as Scenario Sheet Row 74 in `ai-docs/manuals/release-compatibility.md` (Row 73 was already occupied by `261223-bug-agy-lead-prerouter-ceiling-and-diagnostics`).
  - Added `js.hud.card.wakeup` across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), bridged `lastTurnStartedAtMs` in `dashboard-hud.js`, rendered right-aligned muted `.v-wakeup` in `div.v-ident` (including timestamp-only hosted rows and clean wrap at `410px`) wired to `fmtTime` (`relago`) / `dashboard-ticks.js`, and enabled `pointer-events: auto` + a 160ms hover-bridge scoped to `.hud-tooltip[data-card="agent"]` (with in-place SSE refresh preserving pending hide timers) so the exact local clock `title` tooltip is pointer-reachable.
- **Verification:**
  - `go test -race -count=1 ./internal/wslive` and `go test -race -count=1 -run 'TestLastTurnStartedAt|TestChildActiveTime|TestSpawnAgentEvent|TestActivityUnion|TestPhase3ClaudeSlot|TestMissingNativeSessionAsyncClaudeReplaysInput' ./internal/wsagent`: pass
  - `go test -count=1 ./internal/wsi18n ./internal/frontendcontract ./internal/wstestutil` and focused `./internal/wsdashboard` (`TestHUD|TestHolding`): pass
  - `node frontend/build.mjs --install && npm run --prefix frontend verify` (5096 tests + typecheck + node suites + contract): pass
  - `node agents-plugin-tool/internal/wsdashboard/testdata/agents-island.test.cjs`: pass
  - `python3 agents-plugin-tool/scripts/generate-package-assets.py --check`: pass
  - `go test -v -count=1 -tags browser -run '^TestHUDCardBrowser$' ./internal/wsdashboard`: pass (dark + light WCAG AA contrast, placement, wrap, native omission, real pointer transit + `elementFromPoint` hit-testing, 60s `relago` live ticker progression, and hide/reopen re-registration)
- **Review:** Full 4-lens `:large` review (`correctness`, `fit`, `test`, `performance`) over `2e42bd8351b065d21d87393058563ba71530a365..7ee914ba9803e6c823845db84273705e9209d06b` + fresh Round 2 `code-review-correctness:large` over `7ee914ba9803e6c823845db84273705e9209d06b..bc45a403d8227d903065e9304b083c414803a73e` -> clean.

