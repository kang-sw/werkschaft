---
title: "텔레메트리 사용량 미터 모델별 API 환산 비용($) 추정표"
related:
  261122-feat-ws-dashboard-session-stats: "context: plans reuse of the pure `internal/wspricing` package this ticket creates (`(1889)=a`); keeps its own `(94)=a` zero-I/O contract"
  261201-feat-ws-usage-token-acd-views: "context: predecessor that delivered Telemetry View D and the `tokenMatrix` projection this ticket extends"
sage-review-design: completed
sage-review-completeness: completed
sage-review-completeness-reviewed: b7c4794ba752e5d5
sage-review-design-reviewed: b7c4794ba752e5d5
completed: 2026-12-01
---

# Telemetry model pricing and estimated API-equivalent cost

## Background

Telemetry currently exposes token usage without a comparable USD estimate. Add per-model and summary estimated API-equivalent cost to Telemetry View D, using the retained token dimensions and a resilient pricing catalog. Subscription/OAuth usage must never be represented as an actual billed subscription invoice.

Authority: owner-confirmed whiteboard topic `telemetry-cost-pricing-table`, decisions `(1884)=a`, `(1885)=a`, `(1886)=a`, `(1889)=a` on 2026-12-01; technical decisions `(1892)`-`(1895)` were settled from Sage review findings. All decisions below are settled; this ticket captures accepted backlog in `todo/`.

Code evidence at base `e345f55f1` (paths are repository-relative; use symbol searches during implementation):

- `agents-plugin-tool/internal/wsmeta/harness_usage.go`: `HarnessUsageRetentionDays` is 35 (lines 13-15); `InputTokens` is normalized raw non-cached input (line 39), with output, cache-read and cache-write dimensions (lines 45-48). `harness_token_usage_buckets` stores hourly UTC buckets in `metadata.sqlite` through `store.go`, keyed by `(bucket_start, harness, account_key, model)`; the existing ingestion/upsert and pruning preserve these dimensions.
- `agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go`: `defaultTokenUsageFlushDebounce` is 30 seconds (line 15); projections read buckets strictly from RAM with zero disk I/O (line 481). `tokenMatrixHourlyRow` is currently `[6]int64` (line 87); model buckets collapse into hourly totals at lines 559-561 and existing hourly rows are emitted at lines 603-606. USD must be computed before this collapse.
- `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js`: `registerTokenView("telemetry", ...)` and `drawTelemetry` implement Telemetry (lines 1-23), consuming the existing `tokenMatrix` projection supplied by `/rail/usage?history=1`.

## Decisions

- **Shared price source, `(1889)=a`:** This ticket creates `agents-plugin-tool/internal/wspricing` as a pure, zero-I/O package: the built-in fallback table, `as-of`/source metadata, model-ID matching, and an estimate function over an injected catalog (built-in or a validated overlay). The models.dev fetcher and the SQLite Type 2 cache live in a separate component outside `internal/wspricing`; it supplies the validated overlay catalog and never makes the package perform I/O. `261122-feat-ws-dashboard-session-stats` keeps its `(94)=a` zero-I/O contract and reuses `internal/wspricing` instead of creating a second table. Rejected: (b) two separate pricing implementations, because price/matching drift between the composer Stats chip and Telemetry View D; (c) reversing 261122's confirmed `(94)=a` so it consumes the refreshable catalog directly.
- **`wspricing` API shape `(1892)` [technical]:** The estimate input is a package-local token-dimension struct (input, output, cache-read, cache-write), not a wsmeta or wslive type, so a reasoning dimension can be added later without a breaking change. The package also offers a convenience that estimates against the built-in catalog, so 261122's zero-I/O call site needs no catalog plumbing. Rejected: an API shaped around wsmeta buckets or four fixed positional arguments, which would force 261122 to wrap or fork it.
- **Coverage definition and summable fields `(1893)` [technical]:** Coverage is token-weighted: a dimension's tokens are priced when the matched model has a rate for that dimension, and a dimension with zero tokens never makes a model unpriced. Per model and per totals object, the server emits summable scalars: priced USD, priced tokens, unpriced tokens and an unmatched model-row count (one per unpriced harness/model row, so a sum across harnesses counts rows, not distinct models; UI wording must not claim distinct models). A row counts as unmatched only when its model has no catalog match; a matched model missing a rate for a non-zero dimension shows only in the unpriced token count and coverage. The client derives coverage % from summed counts when combining harnesses or windows (View D footer/KPI totals are summed in JS by `tmAddTotals`). Fields added to `tokenMatrixTotals` stay comparable scalars so its zero-value check keeps working. Rejected: emitting only a per-window coverage percentage, which cannot be combined honestly across harnesses.
- **Model matching `(1894)` [technical]:** For each model family, prefer the first-party provider entry in models.dev (`anthropic`, `openai`, `google`) and ignore reseller/aggregator entries. Internal codenames with no first-party entry (for example an agy codename such as `gemini-4-neon-high`) stay unpriced. The built-in fallback follows the same rule, and tests pin matching against real harness identifiers. Rejected: the first or cheapest matching provider entry, which guesses an unrelated price.
- **`asOf` and refresh timing `(1895)` [technical]:** The remote catalog's `asOf` is the time its currently active payload was first fetched and validated, persisted with the payload; the fallback's `asOf` is the built-in table's date. Because a 304 or unchanged response persists nothing, a restart with a cache older than 24 hours sends one new conditional request; injected-clock scheduling tests state this restart behavior explicitly. Rejected: persisting the last check time on every refresh, which would add a write per unchanged check.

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

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for `agents-plugin/`, `agents-plugin-wsflow/`, `agents-plugin-tool/`)
- Convention: ai-docs/manuals/release-compatibility.md (declared for `agents-plugin-tool/internal/`)
- Convention: ai-docs/manuals/performance.md (declared for `agents-plugin-tool/`)
- Convention: ai-docs/manuals/dashboard-style.md (declared for `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wswhiteboard/assets/`, `ai-docs/assets/mockups/`)

Implementation must validate remote structure and rate sanity before swapping the active catalog; malformed/invalid responses cannot destroy a valid cache. Preserve last-valid operation through offline startup, proxy restrictions, timeout, and refresh failure. Validate model matching against real harness identifiers; avoid guessing a price for an unrelated or unknown model. Coverage and unmatched indications must reflect missing prices, including unsupported token dimensions, rather than implying a complete estimate.

Deferred: chart `$` toggle; ingest-time historical price versioning; ReasoningTokens pricing; cache-write TTL differentiation (5m versus 1h); >200k long-context pricing tiers (these dimensions are absent from generic buckets); dual-source LiteLLM fallback. No usage schema migration or new ingestion cost column.

All `go test` and `node --test` execution must run on `w5090` through `D:/sys_lock.sh remote w5090 run`; never run local `go test`. Use fixture-controlled network responses for deterministic tests.

## Prior Decisions

- 261201-feat-ws-usage-token-acd-views (2026-12-01, ticket Decisions): "(2011) i18n. Every user-visible string in the header group and the three views is a `js.usage.*` key present in all 11 locale tables" — bearing: constrains
- 5161a755 (2026-11-30, commit): "wsmeta holds one SQLite handle; dashboard token usage updates hit RAM immediately, flush to SQLite on a 30s debounce ... and /rail/usage?history=1 reads tokenMatrix strictly from RAM with zero disk I/O." — bearing: constrains
- 208ae357 (2026-12-01, commit): "T0: add rolling and sparse hourly fields to the existing tokenMatrix response. Existing readers still use the original fields, and the wsmeta schema and write path are unchanged." — bearing: supports
- 14b3669a (2026-12-01, commit): "Reuse the existing placement callback after interactive height changes in A, C and D. Chromium checks the expanded popover bounds at 1080, 720 and 420 pixels." — bearing: constrains
- 261122-feat-ws-dashboard-session-stats (2026-11-22, ticket Decisions): "Ship a pure, zero-I/O `internal/wspricing` package with a built-in hardcoded table and an explicit as-of date" — bearing: supports (reconciled by `(1889)=a`: this ticket creates that pure package; the fetcher/cache stay outside it)

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsmeta/store.go, agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go, agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js, agents-plugin-tool/internal/wsi18n/tables/*.json, new agents-plugin-tool/internal/wspricing package, new catalog fetcher/cache component files |
| scope.surface | cross-module | wsmeta cache table, wsdashboard projection, additive tokenMatrix JSON fields, dashboard JS and i18n tables |
| scope.new_public_symbol | yes | additive tokenMatrix cost, coverage and source/asOf JSON fields; new package internal/wspricing (catalog type, model matching, estimate function; exact exported names chosen at implementation) per (1889)=a |
| scope.new_type_contract | yes | additive fields on the tokenMatrix response; tokenMatrixHourlyRow [6]int64 must stay unchanged (plan_usage_token_matrix.go#L87) |
| scope.test_surface | new-files | existing plan_usage_token_matrix_test.go, wsmeta/harness_usage_test.go and usage-token-matrix.test.js are extended; catalog, fetcher and cache tests need new files |
| complexity.reuse_points | confirmed | the wsmeta store handle and the tokenMatrix projection are reused; internal/wspricing is created here per (1889)=a and later reused by 261122-feat-ws-dashboard-session-stats; no existing HTTP fetch pattern was confirmed |
| complexity.side_effect_risk | moderate | adds a background network fetch and a SQLite write beside the 30s debounced usage flush, while /rail/usage must stay at zero file touches |
| risk.correctness | high | token-unit normalization, per-model USD before the hourly collapse and model-ID matching can silently misprice or show false coverage |
| risk.fit | moderate | (1889)=a makes this ticket the creator of the single pure internal/wspricing package; its API must stay usable by 261122-feat-ws-dashboard-session-stats without I/O |
| risk.test | moderate | network, ETag, timeout and clock behavior need fixtures and remote-only test execution; browser captures are required for Phase 2 |
| risk.security_or_contract | moderate | a remote payload is validated before replacing the active catalog, and T0 compatibility needs source-backed old/new reader and writer evidence |

## Phases

### Phase 1: Pricing catalog, cache, fallback and server estimates

Create the pure, zero-I/O `agents-plugin-tool/internal/wspricing` package (`(1889)=a`): bundled fallback rates for core Claude, OpenAI/Codex and Gemini/Agy identifiers with source/`as-of` metadata, model-ID matching, and an estimate function over an injected catalog. Implement the separate catalog component, outside `internal/wspricing`, with the additive SQLite Type 2 cache through the existing wsmeta store and the asynchronous 24h models.dev fetcher with ETag requests and validation. Keep the active catalog in RAM, recover last-valid cache at startup, and keep failure/timeout off request latency.

Integrate projection-time calculation into `plan_usage_token_matrix.go`: compute model estimates from all four dimensions before hourly/summary aggregation, preserve token values, and add cost, coverage/unmatched and source/asOf metadata. Optional hourly estimates use additive fields, preserving existing tuples. Document units, coverage calculation and model matching in comments/tests so the UI can explain partial estimates.

Verification boundary (remote Go tests on w5090):

- `internal/wspricing` performs no file or network I/O and imports neither the fetcher/cache component nor wsmeta; its tests run on the built-in table and on an injected overlay catalog.
- Known rates produce correct USD with independent input/output/cache-read/cache-write fixtures; multi-model hourly and summary estimates equal the sum of model estimates. Retained 35-day history receives estimates without ingestion or usage-schema changes.
- Unknown model, missing rate dimension, mixed priced/unpriced usage and zero usage preserve token totals and expose honest coverage rather than false zero/completeness. Summed priced/unpriced token counts across harnesses reproduce the coverage defined in `(1893)`; first-party provider preference and unpriced internal codenames follow `(1894)`.
- Test valid remote response, ETag/304, unchanged payload, malformed schema, invalid rates, timeout, offline startup, fallback-only startup and valid-cache restart. Verify 24h scheduling with an injected clock, including the restart behavior in `(1895)`, and bounded HTTP request behavior.
- Count `/rail/usage` file touches/network waits (both zero) and catalog persistence operations; changed payload commits at most one WAL delta per 24h, unchanged payload commits nothing. Existing usage flushing remains intact.
- Exercise legacy response consumption and old/new SQLite open/write/reopen with the additive table; attach source-backed T0 evidence without changing compatibility gates.

### Result (aa9fb9310) - 2026-12-01

- Landed the pure immutable `wspricing` API and first-party fallback (`bb3feaf75`), asynchronous catalog/cache service (`7609860ec`), and summable projection costs/coverage (`aa9fb9310`). Models without a first-party match remain unpriced; missing nonzero dimensions contribute unpriced tokens without incrementing unmatched rows. All original token columns, schema version 1, and six-integer hourly tuples remain intact. Optional hourly USD is deferred.
- The periodic service has a dedicated shutdown completion channel because existing callers wait on transient probes without closing the daemon. `beginClose` cancels both; `waitClose` joins both before the held metadata store closes.
- Remote verification on `w5090`: `go test ./internal/wspricing ./internal/wspricingcache ./internal/wsmeta -count=1` passed (0.004s / 0.290s / 5.583s); `go build ./internal/wsdashboard` passed. `go test ./internal/wsdashboard -run "Test(TokenMatrix|TokenPricing|Agy.*)" -count=1 -v` passed (0.478s), including legacy JSON reading, per-dimension USD, multi-model/window sums, 35-day retained history, partial coverage and row counting.
- Cache tests cover first-valid fetch `asOf`, ETag/304/canonical unchanged responses, invalid schema/rates, timeout/offline startup, valid-cache restart, injected-clock 24-hour scheduling, body/request bounds and cancellation. Counting seams observe one startup load, one WAL delta per changed check, and zero persistence for unchanged responses. Ten `/rail/usage?history=1` requests completed in 2.956ms total while refresh remained blocked: zero file read/stat/write seam calls, zero additional pricing-store reads/WAL commits/HTTP requests. These are Linux fixture measurements, not physical Windows syscall traces; the request path reads only RAM.
- T0 directional evidence at old `bb3feaf75`: `wsmeta/store.go:43,102-239` (schema version, held open and additive migration) and old `:582-621` (callback-only writes, held reads) are unchanged apart from shifted line numbers; the only schema delta is new `store.go:544-550` (`pricing_catalog`). Old and new `wsmeta/harness_usage.go:139-211` are byte-identical and touch only usage rows/columns. New `wsmeta/pricing_catalog.go:18-39` reads/upserts the singleton cache. `TestPricingCatalogPriorSchemaWriterPreservesUnknownTable` uses the prior schema with unchanged old open/read/write logic, writes usage while downgraded, then reopens the new schema and verifies retained catalog/ETag/asOf and both usage deltas. SchemaVersion remains 1. `plan_usage_pricing_test.go` additionally decodes new responses through the prior token/hourly reader shape.
- Initial new test fixtures crossed a 3H boundary and omitted required SQLite Cutover; corrected fixture setup, then passed. No product contract was changed to satisfy those failures.

### Phase 2: Telemetry cost columns, summary and source transparency

Depends on Phase 1's landed Result and projection. Update `usage-token-view-d.js` and dashboard i18n resources (all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`, not only `en`/`ko`: `TestOtherTablesHoldEveryEnglishKey` requires every table to hold every English key, `agents-plugin-tool/internal/wsi18n/keys_test.go#L152-L173`) to show per-model and summary estimated USD beside token columns. Implement the confirmed label, coverage/unmatched indication (footer/KPI coverage derived from summed priced/unpriced counts per `(1893)`, never by averaging percentages) and source/asOf tooltip. Match existing rolling-window selection and model sorting/rendering behavior. Localized explanatory text distinguishes estimates from billed subscription invoices.

Verification boundary (remote Node and affected Go asset tests on w5090):

- Render known-priced, mixed/unmatched, empty and fallback payloads in both locales. Check model/summary values and source/date tooltip; missing estimates must not render as $0 or complete coverage.
- Verify window changes show matching totals/coverage and existing token columns remain correct. Handle older payloads lacking additive cost fields without rendering failure or invented zero estimates.
- Check LF assets, CSS collision rules, tabular numerals and muted tonal indicators. Capture Telemetry for visual inspection, including partial coverage and fallback; confirm no chart dollar toggle is introduced.
- Run focused View D Node fixtures and affected dashboard/wsmeta Go suites through the mandated remote runner; record commands, results and interactive I/O measurements in the phase Result.


### Result (65cf116fc) - 2026-12-01

- Added per-model, harness, footer and KPI estimated API-equivalent USD and token-weighted price coverage. Unmatched counts say rows, unknown/legacy prices remain unavailable, explicit free prices show $0, and tiny positives show `<$0.01` with a precise tooltip. Source/asOf and the subscription/OAuth invoice explanation are localized in all 11 tables. Existing token columns and rolling controls remain available; no chart dollar toggle was added.
- Local controls retain keyed harness/model rows and footer/KPI nodes. Node operation counts: sorting creates zero cells and patches two headers; zero filtering removes one row; expansion creates/moves zero nodes; fixture layout reads and idle frames are zero. Browser sorting takes 0.9-1.5ms with zero usage requests/animations. These are Linux fixture/browser observations, with zero local-control file I/O by source inspection; physical Windows syscall tracing was not performed.
- `w5090` verification: `node frontend/build.mjs --install` passed; `node --test internal/wsdashboard/usage-token-matrix.test.js` passed 11/11, including en/ko known, partial, unmatched, empty, fallback, legacy, free, tiny and all-range cases, mixed legacy token mass and DOM budgets. `go test ./internal/wsi18n -count=1` passed (7.100s). Asset assembly, asset-ID and required source-fragment checks passed. With Playwright enabled, `go test ./internal/wsdashboard -run TestUsageTokenMatrixBrowser -count=1 -v` passed (12.865s), covering en/ko known, partial and fallback at 1080/720/420 pixels. All changed JS/CSS/CJS/JSON retain LF; all six new `d-price` classes are unique.
- Visual inspection: captured and read `C:/Users/user/AppData/Local/Temp/telemetry-pricing-captures/pricing-en-partial-1080.png`, `pricing-ko-fallback-720.png`, and `pricing-en-partial-420-cost.png`. Numeric columns, muted coverage/unmatched indicators and narrow horizontal scrolling are readable. This feature has no linked approved cost-layout reference, so no cost-reference comparison applies. Predecessor A/C reference captures remain supported.
- Verification limitation / existing follow-up: `TestCSSClassesDoNotCollideAcrossModules` reports five legacy memo overlaps (`.bot-btn`, `.btn`, `.gear`, `.rfoot`, `.shell-bottom`). An expected baseline reproduction with the appended pricing CSS removed produced exactly the same five failures; no pricing class is implicated. Kept those unrelated surfaces unchanged. Full output and baseline proof are retained in `C:/Users/user/AppData/Local/Temp/telemetry-pricing-verification.txt` and the captures directory's `baseline-css.txt`.
- Independent fresh lite review of `ed1f9ec05..65cf116fc` found no actionable correctness or test-integrity defects. It covered the pure package, cache/lifecycle, T0 storage and wire behavior, projections, UI states and test contracts. It used static review plus recorded remote verification; no independent test rerun or physical Windows trace was claimed. Review artifact: `a4941596-01-findings.md` in the generated review cache. Remaining candidate findings: none.
- Initial en/ko fixture assertions used an incorrect explanation key; corrected the test key after diagnosis, then the unchanged product contract passed. All requested phases are complete.


## Resolution (2026-12-01)

Delivered pure first-party pricing, resilient SQLite/background catalog refresh, additive server cost/coverage projections and localized Telemetry estimates. Remote pricing/cache/metadata, projection, Node, i18n, asset and Chromium checks passed; independent lite review clean. Five unrelated baseline CSS collisions remain documented with identical pre-pricing reproduction. Implementation branch retained for lead merge approval.
