---
title: "텔레메트리 커스텀 시간 구간·5시간 리셋 창·슬롯 필터 및 35일 히트맵 모델·비용 보기"
related:
  261201-feat-ws-usage-token-acd-views: prior View C/D and tokenMatrix architecture
  261201-feat-ws-telemetry-cost-pricing-table: prior wspricing catalog and View D USD formatting
  261210-feat-context-bar-morph-and-scoped-telemetry: prior session_token_usage_turns store and shared tokenViewD
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 30cf74fed4afe352
sage-review-completeness-reviewed: 30cf74fed4afe352
completed: 2026-12-16
---

# Telemetry Custom Ranges, Reset Windows, Slot Filters, and 35D Heatmap Pricing

## Background

The Plan Usage popover Telemetry tab (View D, `usage-token-view-d.js:294-384`) currently offers only pre-aggregated rolling presets `3H | 24H | 7D | 35D` (`usage-token-matrix.js:90-100`) over one-hour UTC buckets (`harness_token_usage_buckets`, `wsmeta/store.go:611-623`). It has no custom time range, no exact 5H quota reset-window slice, and no harness/account slot filter because `tokenMatrixView` (`plan_usage_token_matrix.go:604-729`) drops `AccountKey`, while `tokenMatrixHourlyRow` (`[6]int64`, `plan_usage_token_matrix.go:104,699-704`) drops `model` and USD pricing.

Meanwhile, the 35D Heatmap (View C, `usage-token-view-c.js:2-232`) filters only by harness chips and token metrics (`total | output | cacheRead`). It lacks a per-model dropdown filter and an API-equivalent USD (`$`) view backed by `wspricing.Catalog.Estimate` (`internal/wspricing/pricing.go:70-89`).

Sub-hour event-level turn rows already exist in `session_token_usage_turns` (`wsmeta/store.go:627-646`) with epoch-millisecond `ts_ms`, `harness`, `account_key`, `model`, 35-day retention, and the partial index `idx_session_token_usage_expiry ON (ts_ms) WHERE substr(event_id,1,6) <> 'carry:'` (`store.go:646`). Exact 5H `resetsAt` timestamps are already tracked per harness/slot (`plan_usage_probe.go:232-288`, `plan_usage.go:653-741,921-934,1041-1114`, `plan_usage_agy.go:680-777,1022-1068`, `plan_usage_openai.go:86-166,235-244`).

## Decisions

- **(4646)=a**: Scope Telemetry (View D) custom time range, exact minute/second 5H account reset window, and harness/account slot filtering as a post-`v0.55.9` priority feature ticket. *Rejected:* (b) 1-hour bucket approximation without slot filtering; (c) park in `idea/` only.
- **(4648)=a**: Bundle 35D Heatmap (View C) per-model dropdown filter and API-equivalent USD (`$`) metric into this same ticket so both views share the on-demand telemetry query pattern and `wspricing` aggregation. *Rejected:* (b) split into a separate follow-up ticket.

- **(4650)=a**: Keep `3H | 24H | 7D | 35D` as zero-disk-I/O RAM projections. `Custom` / `직접 지정` opens a dedicated modal/overlay dialog where the user enters local start/end dates and `HH:MM[:SS]` times, then clicks explicit Apply (`적용`) before the on-demand sub-hour SQLite query fires; Cancel/close dismisses it, and no query fires on intermediate input edits. `5H reset` uses the exact `[resetsAt - 5h, min(now, resetsAt)]` interval, and slot filtering calls the dedicated on-demand query endpoint. *Rejected:* (b) adding `1H` and using 1h buckets for `Custom`; (c) moving `3H/24H/7D/35D` onto SQLite queries.
- **(4651)=a**: Expose `AgY · Gemini` and `AgY · Claude/GPT` as distinct `5H reset` choices, matching each group's exact `resetsAt` and model family, or all AgY when selected. Show an explicit unavailable/disabled state when `resetsAt` is missing for idle Claude, OpenRouter, or Pi. *Rejected:* (b) collapsing AgY to one entry using the earliest expiring `resetsAt`.
- **(4652)=a**: Map implicit `AccountKey == ""` to the `default` slot, union `(harness="codex", account_key=<slot>)` with `(harness="werk", account_key=<activeOpenAIClientID>)` for the unified active `Codex / OpenAI` account, and list inactive/deleted `account_key` values observed in the 35d window as historical choices. *Rejected:* (b) keeping `codex` slots and `werk` OpenAI accounts strictly separate without cross-harness union.
- **(4653)=a**: In 35D Heatmap (`View C`) `$` mode, render `pricedTokens == 0 && unpricedTokens > 0` cells with dedicated `data-state="unpriced"` visuals distinct from the `uncovered` diagonal hatch, with an unpriced/coverage tooltip; filter the bottom five-harness `.up-tv-c-cards` by selected model when a model filter is active. *Rejected:* (b) rendering unpriced cells as `$0` empty cells and leaving summary cards unfiltered.
- **(4654)=c**: Keep `/rail/usage?history=1` lean and serve 35D model-filtered/hourly-USD grids through a dedicated zero-disk-I/O on-demand RAM endpoint when a model or `$` metric is selected; extend existing dark-theme `.up-tv-c-toolbar` / `.up-tv-d-toolbar` CSS tokens directly, and run a live-mounted UI mockup review before `ready/` promotion and implementation, especially for the View C model-filter layout and View D custom-range modal/overlay with explicit Apply. *Rejected:* (b) embedding full 35D per-model hourly USD in `/rail/usage?history=1`; skipping the live-mounted mockup review.
- **(4655)=ok**: Compatibility is **T0 transparent**: `wsmeta.SchemaVersion = 1` remains unchanged, `tokenMatrixHourlyRow` remains unchanged, and endpoints, parameters, and optional JSON fields are additive. *Rejected:* a schema migration, a T3 old-version boundary, or a non-additive store/wire change.
- **(4656)=ok**: Schedule implementation immediately after the `release/0.55.9` branch cut; keep this ticket in `todo/` until ticket-handler promotion. *Rejected:* implementing before the branch cut, moving this ticket to `ready/` in this drafting pass, or parking it in `idea/`.
- **(4657)=ok**: Use a `wsmeta` range aggregate over `idx_session_token_usage_expiry` with `WHERE ts_ms >= ? AND ts_ms < ? AND substr(event_id,1,6) <> 'carry:'`, merge it under `usageFlushMu` with `s.sessionPending`, and deliver two sequential phases: Phase 1 backend query engine + View D, then Phase 2 View C per-model and `$` heatmap. *Rejected:* scanning cold `sessionUsageCache`, changing 1h buckets to 1m, or combining both phases into one unreviewable slice.
- **(4658)=ok**: Preserve existing `ephemeral_pool.go:1024-1032` and empty-`ReplyID` non-emission boundaries; ephemeral accounting remains tracked separately under audit `(4649)`. *Rejected:* folding ephemeral-pool accounting or empty-`ReplyID` rows into this telemetry query ticket.
- **(4672)=ok**: In 35D Heatmap `Tokens` (`토큰으로 보기`) mode, every heatmap block/card summary MUST always display that block's total estimated API USD amount alongside its token total, with the same unpriced/partial-pricing indicator behavior when pricing is incomplete or missing; `USD/Cost` mode keeps USD primary. The approved Round-2 View C control is a compact Harness dropdown paired with a spanning flex fuzzy-search Model combobox that filters models across and within the chosen harness, with pinned/dropdown stacking above sibling cards so menus never clip. *Rejected:* hiding the USD total in Tokens mode, using a token-only summary, clipping the selector behind adjacent cards, or requiring another mockup after the approved Round-2 live-mount review.

- **(4659) [technical, auto-confirmed from fact-populator gap]**: Let the implementer settle additive HTTP route paths, parameter names, and JSON structs in Phase 1 before frontend wiring, recording them in the Result and contract tests; Phase 2 reuses those conventions. Preserve existing transport, auth wrappers, explicit-query triggers, bounds, and pricing/coverage semantics. Rejected: freezing arbitrary internal wire names during promotion without the query implementation.
- **(4660) [announced, auto-confirmed from fact-populator gap]**: Preserve the < 40,960 B edited-file budget from `261201-feat-ws-usage-token-acd-views` decision (2009). Split growing JS/CSS/Go into sibling modules and update asset registration/source-map/source-parity references as needed; do not copy oversized mockup files wholesale.
- **(4661) [announced, auto-confirmed from fact-populator gap]**: Use existing `agyModelGroupKey` (`agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go:1011-1017`) for AgY reset-window model classification: trim/lowercase; strings containing `claude`/`gpt` or starting `o1`/`o3`/`o4` map to `claude_gpt`; all others map to `gemini`. Reuse the existing classifier so telemetry and quota windows agree.

- **(4662) [technical, auto-confirmed from design-review autonomous issue]**: Preserve persisted-first EventID deduplication when merging bounded SQLite aggregates with pending rows under `usageFlushMu`; exclude pending IDs already persisted before summation, matching `session_usage_route.go:196-205`. Rejected: assuming the flush barrier alone prevents replay after recent-event-cache eviction.
- **(4663) [announced, auto-confirmed from design-review autonomous issue]**: Exact 5H reset selection under (4650)/(4651) uses the matching slot/group explicit `five_hour` window regardless of exhaustion; do not use cross-window/threshold-based `maxPlanReset` or `quotaResetAtForSlot` to pick it (`plan_usage.go:980-1036`, `plan_usage_agy.go:985-1008`).
- **(4664) [announced, auto-confirmed from design-review autonomous issue]**: To satisfy the always-visible USD summary in (4672) while preserving the lean history transport in (4654), request the dedicated RAM-only projection on initial View C open for pinned-day pricing, including unfiltered Tokens mode; model/USD selection also requests it. Rejected: waiting for a model/USD change before showing initial day pricing or embedding priced per-model hourly data in history.

## Constraints

- Applicable manuals from `AGENTS.md` `### Implementation Conventions`: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/dashboard-style.md`, and `ai-docs/manuals/live-ui-workflow.md`.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Performance / V3-DLP hygiene (`performance.md`): `/rail/usage?history=1` MUST stay zero-disk-I/O; 35D heatmap model/USD queries MUST stay RAM-only (`s.tokenBuckets`); sub-hour `[start_ms, end_ms]` SQLite queries run ONLY on explicit user click using `idx_session_token_usage_expiry` (never scanning `carry:` or JSONL).
- Host-neutral verification (`(3909)=a`): NEVER hardcode any machine-specific remote profile name. Instruct checking local `exec.lock_profiles` via `ws/config.get` and omitting `profile` locally when none is configured.
- Unified test wait criteria (`testing.md` & `frontend-authoring.md`): Go tests use `wstestutil.Wait*` / `ShortTimeout*` / fake clock (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`); JS/TS tests use condition-based waits (`TestJSTestwaitRatchet`).
- Fast-verification-first FE (`(3807)=a`): Focused Go + JS unit tests, `npm run --prefix frontend verify`, asset parity, live visual peek; omit broad unfiltered `-tags browser` sweeps unless explicitly opted in.
- i18n parity: Update all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de.json`, `en.json`, `es.json`, `fr.json`, `it.json`, `ja.json`, `ko.json`, `pt-BR.json`, `ru.json`, `zh-Hans.json`, `zh-Hant.json`) verified by `internal/wsi18n/keys_test.go`.
- Compatibility: T0 directional analysis citing `wsmeta/store.go:43,611-646`, `plan_usage_token_matrix.go:104,575-744`, and `daemon_http.go:130`.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js:294-384` — Telemetry (View D) controls and rendering.
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-c.js:2-232` — 35D Heatmap (View C) controls and rendering.
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-matrix.js:90-100` — rolling time-range presets.
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-views.css:189-191` — uncovered-cell visual state.
- `agents-plugin-tool/internal/wsdashboard/assets/usage-popover.js` — Plan Usage popover wiring.
- `agents-plugin-tool/internal/wsdashboard/plan_usage.go:653-741,921-934,1041-1114` — reset timestamps and Plan Usage data.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go:104,575-744` — hourly token matrix projection.
- `agents-plugin-tool/internal/wsdashboard/session_usage_route.go` — session usage and telemetry route surface.
- `agents-plugin-tool/internal/wsdashboard/session_usage.go:18-50,182-185,213-216` — session usage cache, pending rows, and empty-ReplyID behavior.
- `agents-plugin-tool/internal/wsmeta/session_usage.go` — session token usage persistence helpers.
- `agents-plugin-tool/internal/wsmeta/store.go:43,611-646` — schema, hourly buckets, turn rows, retention, and expiry index.
- `agents-plugin-tool/internal/wspricing/pricing.go:70-89` — catalog pricing and `Catalog.Estimate`.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_probe.go:232-288` — quota probe reset timestamps.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_agy.go:84-92,349-361,680-777,1022-1068` — AgY groups and reset windows.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_openai.go:74-80,86-166,170-256` — unified OpenAI account handling and matching.
- `agents-plugin-tool/internal/wsdashboard/account_routes.go` — account and slot route surface.
- `425fb0fe6a1b43a9cacb31618b13eafcd75ebd87` (approved Round-2 live-mount UX, reference only) — `usage-token-view-c.js:180-205,502-713,864-907,976-1005,1092-1107,1178-1188` implements fuzzy model matching, the compact Harness dropdown plus spanning Model combobox, Tokens/USD controls, summary pricing, and unpriced states; `usage-token-views.css:147-379,473-501` and `usage.css:139-142` establish dropdown, unpriced/partial cell, and pinned-over-scroll stacking. Provenance only: this unpushed Office-PC-local commit is not an implementation or verification prerequisite and may be absent on the implementation host. The self-contained UX contract in Decisions and Phases is authoritative.

## Approved Visual Contract

Owner interactively inspected the FE-first live-mounted Round-2 UI and signed off under (4672)=ok; this satisfies the visual gate with no static mockup asset or further mockup approval required (lead clarification 2026-12-15). Implementation on another host must not fetch, inspect, or recreate the Office-PC-local mockup commit. The ticket itself defines the portable acceptance reference: View D explicit-Apply custom modal with local date/time inputs and Cancel/close behavior; exact reset groups and slots; View C compact Harness dropdown plus spanning fuzzy Model combobox; menus above sibling cards; Tokens/USD controls; always-visible block/card USD totals in Tokens mode; distinct unpriced/partial and uncovered states; selected-model summaries. Final browser/Playwright captures and behavioral/unit assertions compare against this contract, including both modes and menu stacking; no comparison to a missing static capture is required.

## Prior Decisions

- ba512bcb5 (2026-12-11, commit): "Reuse the global sanitized bucket values and tokenMatrixModelAgg pricing so session telemetry agrees with View D without changing existing global accounting or daily behavior." — bearing: constrains
- 97f6e532a (2026-12-11, commit): "Extracted the table into tmViewDTable(spec) plus tmDPriceNote. A hostless mount (host === null) returns only the kit before any fetch/interval/listener setup. WsUsage.tokenViewD(doc) wraps it." — bearing: constrains
- 039ecf89b (2026-12-06, commit): "Use the existing injected render clock and local calendar to keep the current marker deterministic across refreshes, hour/day rollover, and DST." — bearing: constrains
- 261203-feat-ws-usage-popover-unified-size (2026-12-03, commit): "Pinned .up-tv-c-toolbar above .up-scroll and pinned View D 6-KPI ribbon, 7D sparkline, pricing disclaimer, and range/filter toolbar above .up-scroll while preserving keyed DOM reuse." — bearing: constrains
- 261201-feat-ws-telemetry-cost-pricing-table (2026-12-01, commit): "Count unmatched harness/model rows once per aggregate and price each input/output/cache-read/cache-write dimension before summary aggregation." — bearing: constrains
- 261201-feat-ws-usage-token-acd-views (2026-12-01, Result (aded69b4d)): "Heatmap cells use local calendar days and distinguish uncovered hours from covered zeroes. T0: add rolling and sparse hourly fields; wsmeta schema and write path are unchanged." — bearing: constrains
- 5161a7552 (2026-11-30, commit): "/rail/usage?history=1 reads tokenMatrix strictly from RAM with zero disk I/O." — bearing: constrains
- 1f7fbca7a (2026-12-15, commit): "SQLite cannot match a partial index on parameterized predicates; keep existing index alongside additive index so schema version 1 stays patch-compatible." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsmeta/session_usage.go, agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go, session_usage_route.go, daemon_http.go, assets/usage-token-view-d.js, assets/usage-token-view-c.js, assets/usage-token-views.css, assets/usage.css, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | wsmeta range aggregate and wspricing.Catalog.Estimate consumed by wsdashboard HTTP endpoints and classic dashboard usage JS/CSS plus wsi18n tables |
| scope.new_public_symbol | yes | New exported wsmeta range-aggregate function/type consumed across packages by wsdashboard, plus new additive HTTP endpoint routes and JSON payload fields |
| scope.new_type_contract | yes | New wsmeta range-query signature/result type and additive on-demand View D and View C HTTP JSON contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/usage-token-matrix.test.js, usage.test.js, usage-slots.test.js, usage-werk.test.js, plus existing Go wsmeta, wsdashboard, and wsi18n suites |
| complexity.reuse_points | confirmed | idx_session_token_usage_expiry in wsmeta/store.go:646, usageFlushMu and s.sessionPending in session_usage.go, s.tokenBuckets in plan_usage_token_matrix.go:608, wspricing.Catalog.Estimate in internal/wspricing/pricing.go:70-89, WsUsage.tokenViewD in usage-token-view-d.js:280-291 |
| complexity.side_effect_risk | moderate | Merges SQLite range aggregates with s.sessionPending under usageFlushMu and adds View D/C HTTP routes while /rail/usage?history=1 must stay zero-disk-I/O and WsUsage.tokenViewD stays intact |
| risk.correctness | high | Sub-hour SQLite plus pending-buffer merge, exact 5H reset bounds, AgY family splits, Codex/Werk account union, and local-timezone DST/unpriced USD math must reconcile without double-counting |
| risk.fit | moderate | Two new endpoints, custom-range modal, 2-level View C combobox, and 11-locale i18n must fit existing popover stacking, WsUsage.tokenViewD modal reuse, and 40 KiB asset budgets |
| risk.test | high | Needs query-count assertions around explicit Apply, timezone/DST and unpriced-cell coverage, focused View C browser stacking checks, and Windows static/testwait ratchets |
| risk.security_or_contract | moderate | Additive T0 wire/query contracts must preserve SchemaVersion 1, tokenMatrixHourlyRow, legacy /rail/usage?history=1 consumers, and existing access-wrapper route guards |

## Phases

### Phase 1: Shared On-Demand Telemetry Query Engine and Telemetry (View D) Custom Range, Exact 5H Reset Window, and Slot Filter

Before frontend wiring, define and test the additive route paths, parameters, and response structs under (4659). Keep modified files below 40,960 B under (4660); preserve existing `WsUsage.tokenViewD` reuse and split sibling helpers instead of importing oversized mockup code. Apply (4661) to the AgY family filter, with classifier parity tests.

Build the shared on-demand telemetry query engine and use it for View D custom ranges, exact minute/second 5H reset windows, and harness/account slot filtering. Preserve the existing rolling presets and the zero-disk-I/O `/rail/usage?history=1` path. `Custom` / `직접 지정` opens a dedicated modal/overlay dialog where the user enters local start/end dates and `HH:MM[:SS]` times, then clicks explicit Apply (`적용`) before the on-demand sub-hour SQLite query fires; Cancel and close dismiss it, and no query fires on intermediate input edits or while the dialog is being edited. `5H reset` uses the exact `[resetsAt - 5h, min(now, resetsAt)]` interval, and slot filtering calls the dedicated on-demand query endpoint. The selector exposes distinct AgY Gemini and AgY Claude/GPT entries with unavailable/disabled states for missing reset timestamps, and unified Codex/OpenAI filtering maps the implicit default and unions the active Codex and Werk account keys while retaining historical choices.

Preserve the persisted-first EventID union across the aggregate/pending merge: exclude already-persisted pending EventIDs before adding their totals, including replay after recent-event-cache eviction. Test replay across a flush without double counting. Select the slot/group explicit `five_hour` window independently of quota exhaustion; test simultaneous five-hour and seven-day windows and healthy accounts.

Merge the bounded `wsmeta` range aggregate with `WHERE ts_ms >= ? AND ts_ms < ? AND substr(event_id,1,6) <> 'carry:'` under `usageFlushMu` with `s.sessionPending`, use `idx_session_token_usage_expiry`, preserve the 35-day retention boundary, and keep ephemeral-pool and empty-`ReplyID` non-emission outside this phase. Add i18n keys for the Custom/`직접 지정` control, dialog title, start/end labels, Apply/`적용`, Cancel, close, and validation text in all 11 locale tables. Retain additive T0 compatibility and avoid schema changes. Focused verification must cover Go `wsmeta` / `wsdashboard` / `wsi18n` tests and the JS `usage-token-matrix.test.js`, `usage.test.js`, `usage-slots.test.js`, and `usage-werk.test.js` suites, including an assertion that no query request fires during intermediate edits or after Cancel/close and that exactly one request fires only after Apply. Also run `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestJSTestwaitRatchet`, `npm run --prefix frontend verify`, asset parity, and a live visual peek. Omit broad unfiltered `-tags browser` sweeps unless explicitly opted in.

### Result (4b4a5712e4) - 2026-12-16

- Added viewer-guarded, no-store `GET /rail/usage/telemetry`. Accept one of `startMs` and `endMs` with optional `slot`, `slot` plus `preset=3h|24h|7d|35d`, or `slot` plus `reset=1`. Only AgY reset requires `group=gemini|claude_gpt` and allows `scope=all` for both families on the selected clock. Responses carry `{startMs,endMs,pricing,harnesses}` with rolling-window totals and model lists. Invalid or unavailable choices return 400, non-GET 405, unavailable ledger 503.
- Exact requests merge half-open indexed SQLite ranges with pending events under the flush barrier. Persisted IDs win even after eviction. Reset uses the explicit five-hour clock independently of quota exhaustion. RAM history adds opaque slot choices, with historical entries and an exact active Codex/Werk identity union preserving each harness's totals.
- View D sends local date and time drafts only on Apply, preserves edits across refresh, and cancels stale requests. Unfiltered presets and the hostless table stay local. Supplemental wsi18n tables extend all 11 locales within the file budget. Restored missing VM fixture helpers and allowed the documented browser capture directory through TestMain.
- T0 in both directions. New binaries read the same schema 1 ledger and buckets as old binaries (`wsmeta/store.go:43,611-646`). The route is additive (`daemon_http.go:130-132`). Prior clients consume the unchanged six-value hourly rows and ignore slots (`plan_usage_token_matrix.go:118,599-753`, `assets/usage-token-matrix.js:78-101,180-191`). No data conversion or recovery is required.
- Verification passed on Go 1.23.12 for focused wsmeta, wsdashboard, wsi18n, frontendcontract and wstestutil checks including all three wait/platform guards and the telemetry race filter. One settings-page test skipped in short mode passed separately. SQLite EXPLAIN used idx_session_token_usage_expiry. Six focused Node files passed (69 tests). Frontend verify passed 4,270 tests and asset parity passed. Build emitted one existing remote-chat.mjs size warning. Compared isolated Chromium telemetry-custom-dialog.png and telemetry-custom-selected.png vs Approved Visual Contract — match, including seconds, Apply/Cancel, slot, reset and exact range.
- Additional baseline checks still flag the dashboard-wide backdrop-filter assertion and audit_display.go harness literals outside these edits.
- Independent lite correctness and performance reviews were clean over `078a2a928d..4b4a5712e4`.

### Phase 2: 35D Heatmap (View C) Per-Model Filter and API-Equivalent USD ($) Metric

Preserve the (4660) file budget, including sibling asset registration and source-map/parity references for splits.

Request the dedicated RAM-only projection when View C opens to price the pinned local day even in the initial unfiltered Tokens state. Preserve the lean history payload and unchanged six-field hourly rows. Test initial day/card USD totals before any model/USD interaction, including partial/unpriced coverage.

Sequentially reuse the Phase 1 query and pricing conventions for View C. Keep base popover transport lean and serve the selected model and `$` view through RAM-only `s.tokenBuckets` per-model data and `wspricing.Catalog.Estimate` hourly grids through a dedicated on-demand RAM endpoint. Use the approved two-level control: a compact Harness dropdown paired with a spanning flex fuzzy-search Model combobox that filters models across and within the chosen harness. Keep the dropdown/menu stacking above sibling cards (the pinned control layer above the scroll/card layer) so menus never clip. Render distinct unpriced and partial-cell states with tooltips, preserve uncovered-hour semantics, and filter the bottom five-harness `.up-tv-c-cards` by the selected model. Every heatmap block/card summary MUST always show the block's total estimated API USD alongside its token total in Tokens (`토큰으로 보기`) mode, retaining the same unpriced/partial-pricing indicator when pricing is incomplete or missing; USD/Cost mode keeps USD primary. Pin the bottom summary to the selected day/model with API-equivalent `$` formatting. Extend the existing dark-theme `.up-tv-c-toolbar` / `.up-tv-d-toolbar` CSS tokens. The owner-approved live-source contract above is portable and requires no local reference commit or static capture. The approved Round-2 live-mounted UI mockup review is the final mockup gate for the View C model-filter layout and View D custom-range modal/overlay with explicit Apply; no additional mockup is required. Add the required i18n keys to all 11 locale tables and preserve locale-key parity.

Focused verification should repeat the relevant Go `wsmeta` / `wsdashboard` / `wsi18n` tests and JS `usage-token-matrix.test.js` / usage unit tests. Add a targeted frontend assertion that each View C block/card summary's total USD remains visible in both Tokens and USD/Cost modes, including incomplete/missing pricing indicator behavior; cover the two-level fuzzy model selector, harness scoping, and menu stacking in the focused View C/browser fixture. Also run `TestTestwaitRatchet`, `TestWindowsTestStaticGuards`, `TestJSTestwaitRatchet`, `npm run --prefix frontend verify`, asset parity, and a live visual peek. Omit broad unfiltered `-tags browser` sweeps unless explicitly opted in.

### Result (0aac0e1e44) - 2026-12-16

- Added viewer-guarded, no-store `GET /rail/usage/heatmap` with an optional exact `model` query. A valid choice that has aged out returns an empty 200. The response contains `hourlyStart`, `bucketMs`, `hourlyCount`, `pricing` and per-harness sparse priced hours plus 3h and 7d rolling windows. The server snapshots matching RAM buckets, then prices them outside the ingestion lock. This route needs no ledger or refresh.
- View C requests prices on open, model changes and USD selection. Harness changes and fuzzy keyboard search stay local. The pinned day and all ten rolling blocks show both units in both modes, including partial and missing coverage. Hourly colors distinguish unpriced, partial, covered zero and uncovered hours. Refresh preserves the active draft, superseded requests are cancelled and failures restore unfiltered history with a visible notice. Eleven supplemental locale tables stay within budget.
- T0 in both directions. The endpoint is additive (`daemon_http.go:131-133`). Schema 1 and the six-field history projection remain unchanged (`wsmeta/store.go:43,611-646`, `plan_usage_token_matrix.go:118,714-718`). New clients still read old hourly rows in `assets/usage-token-matrix.js:180-193`, and old clients need no new request. No persisted data changes.
- Focused Go checks passed for wsmeta, wsdashboard, wsi18n, all three static guards and both touched packages' targeted race suites. All 75 focused Node tests and 4,270 frontend tests passed, including TypeScript and source contracts. Asset parity, assembly and source-map checks passed. One pre-existing remote-chat.mjs size warning appeared during the build.
- Compared isolated Chromium heatmap-menu.png, heatmap-menu-compact.png, heatmap-tokens.png and heatmap-usd.png vs Approved Visual Contract — match. The browser verified menu hit targets over the grid and cards, both labels on all 11 summaries, and five usage modes. The geometry check now samples the moving bottom-bar anchor and popover together within the same one-pixel tolerance. Korean coverage labels wrap at word boundaries. No live daemon changes.
- Additional checks reproduced only pre-existing failures in the dashboard backdrop-filter assertion (106/107 usage tests passed) and the audit_display.go harness-literal guard. Neither affected file changed.
- Independent lite correctness and performance reviews were clean over `132a469367..0aac0e1e44`.
