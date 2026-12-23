---
title: "우상단 서브에이전트 뱃지 호버 카드 마지막 착수(wakeup) 상대 시각 표시"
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
  - *On-disk `wsagent.Record` (`agent.json`, SQLite `wsmeta` `snapshot_json`, durable-process store):* Older binaries preserve unknown top-level JSON members via `UnmarshalJSON` (`internal/wsagent/record.go:459-514` -> `rec.unknown`) and re-overlay them verbatim in `MarshalJSON` (`internal/wsagent/record.go:522-547`) across `writeRecord` (`record.go:664-676`), SQLite `persistSQLiteRecord` (`runner_meta.go:94-133` -> `wsmeta.PutRecord`/`PatchRecord` `internal/wsmeta/records.go:75-99`), and `PutDurableAgentRecord` (`runner_durable.go:102-108`). Older binaries therefore do not drop `last_turn_started_at` on read or rewrite. Both explicit-field reconstruction paths — `durableHistoryProjection` (`runner_durable.go:120-146`) and `closedSummary.record()` (`runner_closed_cache.go:53-70`) — must copy `LastTurnStartedAt` so legacy/closed projections do not drop it.
  - *Wire and page-embedded JSON (`wslive.Event`, `wslive.Agent`, `HUDNode`, `.ag-hud-data`):* Strictly additive `omitempty` integer-ms field (`lastTurnStartedAtMs`); older Go and browser consumers ignore unknown fields, and the updated frontend omits the caption when the field is absent or `0`.

## Constraints

- **Binding manuals (`AGENTS.md` Implementation Conventions):** follow `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/live-ui-workflow.md`.
- **No extra hot-path I/O:** Piggyback `last_turn_started_at` onto the existing turn-start checkpoint, live event projection, and HUD page snapshot without introducing new disk reads or SQLite queries.
- **11-locale i18n parity:** Every new i18n key added to `en.json` must be translated across all 11 locale tables (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`) under `agents-plugin-tool/internal/wsi18n/tables/` and pass `wsi18n` parity and used-key tests.
- **Preserve existing duration display:** Keep the cumulative active duration (`activeSince` / `elapsedMs`) in `div.v-run-foot` unchanged; the wakeup caption in `div.v-ident` is strictly additive and distinct.
- **Out of scope:** Board overview agent popovers (`frontend/src/overview-agents.ts` and `/board/overview-agents`) are a separate surface and untouched by this ticket.

## Phases

### Phase 1: Persist, project, and render last-wakeup relative timestamp on HUD hover card

#### Backend persistence and HUD projection

- Add `LastTurnStartedAt int64` (`json:"last_turn_started_at,omitempty"`) to `wsagent.Record` (`internal/wsagent/record.go`), stamped alongside `rec.TurnStartedAt = startedAt` at the turn-start checkpoint (`internal/wsagent/runner_conv_input.go`) on both initial turn start and subsequent `mailbox.send` follow-up wakeups. Never clear `LastTurnStartedAt` in `clearActiveTurn` (`internal/wsagent/active_time.go`).
- Preserve and propagate `LastTurnStartedAt` ungated by active-turn / running status through:
  - `closedSummary.record()` (`internal/wsagent/runner_closed_cache.go`)
  - `durableHistoryProjection()` (`internal/wsagent/runner_durable.go`)
  - `wsagent.State` (`internal/wsagent/runner_state.go` including `closedState`, and `internal/wsagent/runner_conv_state.go` without the `c.turn && TurnOpen` gate)
  - `SpawnAgentEvent` (`internal/wsagent/spawn_live.go`, ungated by `StatusRunning`) -> `wslive.Event` (`internal/wslive/state.go`) -> live projection row and `wslive.Agent` (`internal/wslive/state_projection.go`, `internal/wslive/snapshot.go`)
  - `HUDNode.LastTurnStartedAtMs` (`json:"lastTurnStartedAtMs,omitempty"`, `internal/wsdashboard/pageview_hud.go`).
- Pre-upgrade / legacy record fallback: when projecting `HUDNode.LastTurnStartedAtMs` for a hosted row whose `LastTurnStartedAt == 0`, fall back in order to `TurnStartedAt` (if `> 0`), then `LastActiveAt`, then `CreatedAt` (following the existing `LastActiveAt -> CreatedAt` precedent in `internal/wsagent/record.go` and `agent_delivery.go`). Omit (`0`) if none is available or for native rows (`n.native`).
- Record the T0 verdict as Scenario Sheet Row 73 in `ai-docs/manuals/release-compatibility.md`.

#### Frontend HUD bridge, hover card, styling, and i18n

- Bridge `lastTurnStartedAtMs` from `.ag-hud-data` into `entry.data` in `internal/wsdashboard/assets/dashboard-hud.js` (`hudUpdateNode`) and add `lastTurnStartedAtMs?: number` to `CardNode` in `frontend/src/hud-card.ts`.
- Add localized hover-card wakeup label key(s) in all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (e.g., Korean `{0} 착수` producing `5분 전 착수` / `방금 전 착수`, English `Started {0}` producing `Started 5m ago` / `Started just now`, and natural equivalents across all remaining locales).
- Render the muted relative-time caption in `div.v-ident` (`frontend/src/hud-card.ts`, `internal/wsdashboard/assets/dashboard-hud-card.css`) right-aligned (`margin-left: auto; flex: none`), wrapping cleanly to a second line when chips fill the `410px` card width, omitted when `lastTurnStartedAtMs` is absent/`0` or on native rows.
- Wire the embedded `<time>` element through the existing `fmtTime` (`relago`) and `dashboard-ticks.js` 1s ticker path so the relative age refreshes live while hovered and shows the exact local timestamp via its native tooltip (`title`).
- Rebuild and sync embedded frontend assets (`node frontend/build.mjs --install` and package-asset generation parity).

#### Verification

- Go unit/projection tests:
  - `internal/wsagent`: `LastTurnStartedAt` stamped on initial turn and overwritten on follow-up wakeup, preserved across turn settlement/failure, preserved through `closedSummary.record()`, `durableHistoryProjection()`, and `Record` JSON/SQLite round-trip unknown-field retention.
  - `internal/wslive`: `LastTurnStartedAt` survives `Event -> row -> Agent` projection for both running and settled hosted children.
  - `internal/wsdashboard`: `pageview_hud_test.go` / `pageview_holding_test.go` verify `lastTurnStartedAtMs` projection for running and settled rows, pre-upgrade fallback ordering, and omission on native rows.
  - `internal/wsi18n`: all 11-locale parity and used-key tests pass.
- Frontend and contract checks (fast-verify first per `ai-docs/manuals/frontend-authoring.md`):
  - `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, package-asset generation check, `internal/frontendcontract`.
  - `frontend/src/hud-card.test.ts`: renders right-aligned wakeup caption for running/idle/failed hosted rows, omits for native or missing timestamp, preserves existing chips and cumulative duration.
  - Targeted browser test (`internal/wsdashboard/testdata/hud-card.browser.cjs` / `go test -tags browser -run TestHUDCard ./internal/wsdashboard`): verify right-aligned placement in `div.v-ident`, localized relative caption, native exact-time tooltip, and non-overlapping wrap with long playbook names.
