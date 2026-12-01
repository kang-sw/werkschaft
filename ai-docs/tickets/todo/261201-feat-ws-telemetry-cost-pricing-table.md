---
title: "텔레메트리 사용량 미터 모델별 API 환산 비용($) 추정표"
---

# Telemetry model pricing and estimated API-equivalent cost

## Context

Telemetry currently exposes token usage without a comparable USD estimate. Add per-model and summary estimated API-equivalent cost to Telemetry View D, using the retained token dimensions and a resilient pricing catalog. Subscription/OAuth usage must never be represented as an actual billed subscription invoice.

Authority: owner-confirmed whiteboard topic `telemetry-cost-pricing-table`, decisions `(1884)=a`, `(1885)=a`, `(1886)=a` on 2026-12-01. All policy decisions below are settled; this ticket captures accepted backlog in `todo/`.

Code evidence at base `e345f55f1` (paths are repository-relative; use symbol searches during implementation):

- `agents-plugin-tool/internal/wsmeta/harness_usage.go`: `HarnessUsageRetentionDays` is 35 (lines 13-15); `InputTokens` is normalized raw non-cached input (line 39), with output, cache-read and cache-write dimensions (lines 45-48). `harness_token_usage_buckets` stores hourly UTC buckets in `metadata.sqlite` through `store.go`, keyed by `(bucket_start, harness, account_key, model)`; the existing ingestion/upsert and pruning preserve these dimensions.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go`: `defaultTokenUsageFlushDebounce` is 30 seconds (line 15); projections read buckets strictly from RAM with zero disk I/O (line 481). `tokenMatrixHourlyRow` is currently `[6]int64` (line 87); model buckets collapse into hourly totals at lines 559-561 and existing hourly rows are emitted at lines 603-606. USD must be computed before this collapse.
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js`: `registerTokenView("telemetry", ...)` and `drawTelemetry` implement Telemetry (lines 1-23), consuming the existing `tokenMatrix` projection supplied by `/rail/usage?history=1`.

## Decisions

- **Catalog, `(1884)=a`:** Use `models.dev` (`https://models.dev/api.json`) with best-effort background refresh once per 24 hours, ETag / `If-None-Match`, and schema/sanity validation before replacing the active map. Ship a binary built-in fallback covering core Claude, OpenAI/Codex, and Gemini/Agy models. Fetch failures and timeouts silently retain the last valid cached catalog, or use built-in pricing when no valid cache exists. Requests never wait for network access. Rejected: LiteLLM `model_prices_and_context_window.json` alone; static built-in pricing without refresh. Dual models.dev + LiteLLM fallback is deferred for a possible future extension.
- **Projection, `(1885)=a`:** Calculate USD server-side from the existing 35-day per-model hourly buckets at projection time. Change neither the usage bucket schema nor ingestion. Existing retained history immediately receives estimates using the active catalog. Apply the matching model's input, output, cache-read and cache-write USD rates to their respective dimensions, with catalog units normalized explicitly; raw non-cached input must not have cache tokens subtracted again. Calculate each model's USD before combining model rows into hourly or summary projections. Rejected: ingest-time `estimated_cost_usd` on usage buckets.
- **UI, `(1886)=a`:** Telemetry View D shows per-model and summary **"Est. API equiv." ($)** alongside existing token columns, coverage % / unmatched-model indication, and a tooltip with pricing source and `asOf` date (models.dev date versus fallback). Unknown models must remain visibly unpriced rather than silently counting as $0. Partial totals must disclose their coverage. Server projection may attach hourly estimated cost for future chart reuse; a chart dollar toggle is deferred.
- **Honest labeling:** All costs are estimated API-equivalent USD, including subscription/OAuth harnesses. They are not actual billed invoices. Surface the active pricing source/date so retroactive estimates are understandable when current pricing changes.
- **Storage:** Pricing catalog cache is Storage Type 2, small mutable state, in the existing `wsmeta` `metadata.sqlite`. Hold one DB handle; load the cache into RAM at startup. Persist one WAL delta at most once per 24 hours and only if a validated remote payload changed. An unchanged response, including HTTP 304, produces no persistence write. Do not create a daily rewritten JSON catalog file.
- **Compatibility: T0 transparent.** Additive JSON fields on `tokenMatrix` and a new additive SQLite cache table (`CREATE TABLE IF NOT EXISTS`) only. Preserve existing JSON fields, types, hourly tuple shape, bucket data, and old calls. Older binaries ignore the new fields/table safely; reopening the new binary reads retained cache state. No hello/protocol or database-version rejection boundary is authorized. At implementation verification, cite actual old/new reader and writer source lines and demonstrate old-version writes preserve the new table; this is the evidence needed to confirm the intended T0 verdict.

## Constraints

Applicable implementation manuals from `AGENTS.md` (read before touching covered paths):

- `ai-docs/manuals/shipped-surface-boundary.md`: applies throughout `agents-plugin-tool/`; downstream-first Go/JS behavior and shipped text must not assume this repository's tickets, paths, or operational posture.
- `ai-docs/manuals/release-compatibility.md`: applies to `agents-plugin-tool/internal/`; retain T0 across the response and shared SQLite cache. Provide directional old/new read/write/reopen evidence.
- `ai-docs/manuals/performance.md`: applies throughout `agents-plugin-tool/`; Type 2 cache in the held SQLite store, RAM reads, delta persistence and measured per-action file operations. `/rail/usage` performs **0 file touches and 0 network waits**. Preserve existing 30-second debounced usage WAL flushing independently of catalog refresh. Follow Frontend Minimal Updates: patch affected keyed rows, batch writes before layout reads, and avoid idle frame work.
- `ai-docs/manuals/dashboard-style.md`: applies to dashboard assets; use borderless Material tonal surfaces, `font-variant-numeric: tabular-nums`, restrained muted coverage/fallback indicators, LF JS/CSS line endings, and `d-` prefixes for any new CSS classes (`css_collision_test.go`).
- Conditional path obligations: read `ai-docs/manuals/frontend-typescript.md` if adding independent frontend modules/pure frontend logic or touching frontend/generated paths; existing classic JS assets need no incidental conversion. If MCP paths become necessary, read `ai-docs/manuals/ws-mcp.md` before editing. No MCP interface change is part of this feature.

Implementation must validate remote structure and rate sanity before swapping the active catalog; malformed/invalid responses cannot destroy a valid cache. Preserve last-valid operation through offline startup, proxy restrictions, timeout, and refresh failure. Validate model matching against real harness identifiers; avoid guessing a price for an unrelated or unknown model. Coverage and unmatched indications must reflect missing prices, including unsupported token dimensions, rather than implying a complete estimate.

Deferred: chart `$` toggle; ingest-time historical price versioning; ReasoningTokens pricing; cache-write TTL differentiation (5m versus 1h); >200k long-context pricing tiers (these dimensions are absent from generic buckets); dual-source LiteLLM fallback. No usage schema migration or new ingestion cost column.

All `go test` and `node --test` execution must run on `w5090` through `D:/sys_lock.sh remote w5090 run`; never run local `go test`. Use fixture-controlled network responses for deterministic tests.

## Phases

### Phase 1: Pricing catalog, cache, fallback and server estimates

Implement the pricing service and additive SQLite Type 2 cache through the existing wsmeta store. Bundle fallback rates for core Claude, OpenAI/Codex and Gemini/Agy identifiers; retain source/date metadata. Add the asynchronous 24h models.dev fetcher with ETag requests and validation. Keep the active catalog in RAM, recover last-valid cache at startup, and keep failure/timeout off request latency.

Integrate projection-time calculation into `plan_usage_token_matrix.go`: compute model estimates from all four dimensions before hourly/summary aggregation, preserve token values, and add cost, coverage/unmatched and source/asOf metadata. Optional hourly estimates use additive fields, preserving existing tuples. Document units, coverage calculation and model matching in comments/tests so the UI can explain partial estimates.

Verification boundary (remote Go tests on w5090):

- Known rates produce correct USD with independent input/output/cache-read/cache-write fixtures; multi-model hourly and summary estimates equal the sum of model estimates. Retained 35-day history receives estimates without ingestion or usage-schema changes.
- Unknown model, missing rate dimension, mixed priced/unpriced usage and zero usage preserve token totals and expose honest coverage rather than false zero/completeness.
- Test valid remote response, ETag/304, unchanged payload, malformed schema, invalid rates, timeout, offline startup, fallback-only startup and valid-cache restart. Verify 24h scheduling with an injected clock and bounded HTTP request behavior.
- Count `/rail/usage` file touches/network waits (both zero) and catalog persistence operations; changed payload commits at most one WAL delta per 24h, unchanged payload commits nothing. Existing usage flushing remains intact.
- Exercise legacy response consumption and old/new SQLite open/write/reopen with the additive table; attach source-backed T0 evidence without changing compatibility gates.

### Phase 2: Telemetry cost columns, summary and source transparency

Depends on Phase 1's landed Result and projection. Update `usage-token-view-d.js` and applicable dashboard i18n `en`/`ko` resources to show per-model and summary estimated USD beside token columns. Implement the confirmed label, coverage/unmatched indication and source/asOf tooltip. Match existing rolling-window selection and model sorting/rendering behavior. Localized explanatory text distinguishes estimates from billed subscription invoices.

Verification boundary (remote Node and affected Go asset tests on w5090):

- Render known-priced, mixed/unmatched, empty and fallback payloads in both locales. Check model/summary values and source/date tooltip; missing estimates must not render as $0 or complete coverage.
- Verify window changes show matching totals/coverage and existing token columns remain correct. Handle older payloads lacking additive cost fields without rendering failure or invented zero estimates.
- Check LF assets, CSS collision rules, tabular numerals and muted tonal indicators. Capture Telemetry for visual inspection, including partial coverage and fallback; confirm no chart dollar toggle is introduced.
- Run focused View D Node fixtures and affected dashboard/wsmeta Go suites through the mandated remote runner; record commands, results and interactive I/O measurements in the phase Result.
