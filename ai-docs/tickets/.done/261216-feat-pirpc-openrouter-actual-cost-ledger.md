---
title: pi-rpc·OpenRouter 실제 API 소모 금액 원장 기록 및 출처 구분
related:
  261216-feat-unified-model-selector-and-overlay-expansion: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261216-feat-pirpc-openrouter-model-catalog-refresh: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261216-feat-openrouter-usage-aggregation-and-pricing-catalog: downstream aggregation and pricing-catalog consumer (canonical order per Owner (5465)=a)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 25f8c4acc6b3fa37
sage-review-completeness-reviewed: 25f8c4acc6b3fa37
completed: 2026-12-18
---

# Persist Pi-RPC and OpenRouter Provider-Reported Spend with Provenance Separation

## Background

During dogfooding of `pi-rpc` with OpenRouter (2026-12-16), session usage cost was not displayed or recorded for OpenRouter models. Because OpenRouter routes dynamically across upstream providers at variable prices, recording actual API-reported spend is materially more accurate and actionable than relying solely on `tokens * default catalog rate` estimates.

Verified codebase evidence:

- Session usage cost estimation (`agents-plugin-tool/internal/wspricing/pricing.go:42-87`, `wspricingcache/catalog.go:18-95`) multiplies tokens by built-in + 24h-cached `models.dev` rates and explicitly rejects `openrouter/...` prefixes (`pricing.go:42-68`), leaving OpenRouter tokens in `UnpricedTokens` so the session modal renders `"—"` (`agents-plugin-tool/frontend/src/lib/session-usage-modal.ts:337-343`).
- On the wire, `pi-rpc` already emits `usage.cost.total`, component costs (`input`, `output`, `cacheRead`, `cacheWrite`), a provenance boolean `usage.cost.totalFromProvider`, compaction usage (`compaction_end.result.usage.cost`), and cumulative session `get_session_stats.data.cost` (`agents-plugin-tool/internal/wsagent/testdata/pi-compaction-probe.jsonl:4,9,13`, `pi-abort-resume.jsonl:6,25`).
- `pirpc_mapper.go:95-111,521-580,688-735` currently parses only `usage.cost.total` into live `UsageCost.USD` (without setting `Estimate`, losing `totalFromProvider` and component costs) and writes `cost_usd` to audit bodies (`audit_pirpc.go:281-307`). Meanwhile, `TokenUsageDelta` (`agents-plugin-tool/internal/wsagent/backend.go:679-699`) and SQLite token tables (`session_token_usage_turns`, `harness_token_usage_buckets`, `harness_token_usage_daily` in `agents-plugin-tool/internal/wsmeta/store.go:611-664`) have no cost columns, so Pi-reported cost never enters the session token ledger or telemetry rollups.
- Separate account-level OpenRouter spend (`/api/v1/key`, `/api/v1/credits` in `agents-plugin-tool/internal/wscred/openrouter_usage.go:14-47`, 10m debounce in `agents-plugin-tool/internal/wsdashboard/plan_usage_openrouter.go:14,51-56`, `openrouter_balance_buckets` in `agents-plugin-tool/internal/wsmeta/store.go:577`) and native `werk` cost aggregates (`werk_model_usage.cost_usd` in `wsmeta/store.go:542-570`) exist independently.

## Decisions

- **(4566)=a (Owner confirmed 2026-12-16):**
  1. Run a one-time empirical capture of `pi` v1.5.2 against a real OpenRouter call before `ready/` promotion to verify whether `pi` emits `usage.cost.totalFromProvider: true` with actual routed OpenRouter charges (and if not, settle the fallback path — e.g., OpenRouter generation/response ID lookup or upstream fix — during Office refinement).
  2. Persist per-turn / per-session reported cost and provenance (`totalFromProvider`, optional component costs, distinguishing missing vs explicit zero) via a **pure T0** additive SQLite ledger and optional API fields without bumping the SQLite schema version or altering legacy token-ledger columns.
  3. Separate cost provenance explicitly in API responses and dashboard/telemetry UI into three distinct categories: **Provider-reported actual spend** (`totalFromProvider: true`), **Pi-reported estimate** (`totalFromProvider: false`), and **Catalog estimate** (`models.dev` × tokens).
  - *Rejected (scope clarified in alignment with #2 `(5376)=a` and `(5467)=a`):* Implicit `openrouter/<provider>/<model>` first-party catalog price fallback inside `wspricing` for provider-actual spend and session-usage display (Option `b`). This rejection applies to provider-actual / session-usage display and does NOT forbid explicitly labeled pricing-catalog estimates in #2's token matrix.
  - *Rejected:* Bumping the SQLite schema version (triggers old-reader refusal at `agents-plugin-tool/internal/wsmeta/store.go:243-244`, creating an unnecessary T3 boundary).
- **(5465)=a (Owner confirmed 2026-12-17):** Canonical 3-stage OpenRouter order — #1 actual cost ledger -> #2 usage aggregation & pricing catalog -> #3 key/account integration.
- **(5467)=a (Owner confirmed 2026-12-17):** Three distinct labeled provenance categories — provider actual, Pi estimate, and pricing-catalog estimate — with direct/provider-actual preferred and no double counting.
- **Pre-ready empirical capture gate — SATISFIED (verified 2026-12-17):** One-time capture of `@earendil-works/pi-coding-agent@1.5.2` via `pi-mux-host.mjs --stdio` against a real OpenRouter call to `deepseek/deepseek-v4.1-flash-1214` confirmed:
  - `message_end.message.usage.cost.totalFromProvider: true` with nonzero provider-billed `total: 0.00001126` USD (296 input / 3 output / 256 cacheRead / 555 total tokens) and `responseId: "gen-..."` — so no fallback lookup path (e.g., generation/response ID lookup) is required.
  - Empirical double-counting invariant: per-component cost fields (`0.0001776 + 0.000009 + 0.00003072 = 0.00021732`) remain catalog-rate estimates (~19x higher than provider-billed `total: 0.00001126`), so when `totalFromProvider: true` the ledger MUST record `cost.total` as authoritative and NEVER sum component fields.
  - `get_session_stats.data.cost` equals `0.00001126` (cumulative consistency) but carries no provenance flag, so provenance MUST be captured from `message_end` events.
- **(5370)=a alignment:** #2's Owner-confirmed `(5370)=a` already settles unified OpenRouter totals with additive per-harness (`pi` / `werk`) breakdown, so #1's provenance fields support unified provenance display without contradicting `(5370)=a`.
- **Compatibility tier:** **T0 transparent** (additive SQLite table following `wsmeta/store.go:625-650` + optional JSON API fields + unchanged legacy `session_token_usage_turns` and schema version; old binaries ignore the additive table and optional fields without data loss). Source-backed T0 proof, following the scenario-sheet precedent in `ai-docs/manuals/release-compatibility.md` row 48: `SchemaVersion` remains `1` (`agents-plugin-tool/internal/wsmeta/store.go:43`) and migration refuses only a newer stored version (`agents-plugin-tool/internal/wsmeta/store.go:234-246`), while schema DDL applies with `CREATE TABLE/INDEX IF NOT EXISTS` (`agents-plugin-tool/internal/wsmeta/store.go:247-251`); the old binary never names, reads, rewrites, or drops the additive table, and reimport clears only `keyedTables` (`agents-plugin-tool/internal/wsmeta/import.go:128-132`, `agents-plugin-tool/internal/wsmeta/store.go:844-853`), so the additive table must stay out of `keyedTables` (guarded by the additive-table test pattern in `agents-plugin-tool/internal/wsmeta/daily_usage_test.go:68-75`); reopening the new binary after an old binary run finds the table rows intact and the legacy columns untouched.

- **(5539), technical, auto-confirmed from fact-population gap:** Use separate additive `harness_cost_events` and `harness_cost_seen` tables over adding cost columns to legacy token tables. The event row contains `event_id` (TEXT primary key), `ts_ms`, root/reply/agent/parent IDs, harness/account/provider/model/project identity, `event_kind` (message or compaction), four token dimensions, nullable total and component USD costs, and provenance (`provider_actual`, `pi_estimate`, or `none`). Presence is independent of value: explicit zero is retained; missing total is NULL; only an explicit true provider flag establishes provider actual. Components are informational and never summed into provider total. Keep event identity and original event time stable across replay; a process-local counter is insufficient for durable deduplication. A separate seen row keyed by event_id gates detail, carry and daily writes atomically, including after detail pruning. Retention bounds remain subject to (5540). Rejected: legacy table ALTERs and detail-only deduplication, which cannot protect replay after pruning. Source shape: `wsmeta/store.go:627-650`, `wsagent/runner_events.go:540-544`.
- **(5541), technical, auto-confirmed from fact-population gap:** Use additive `harness_cost_daily`, keyed by day/harness/account/provider/model/project/provenance, storing total USD, four attributed token dimensions, event count and update time. Preserve NULL/zero distinction with a separate `none` provenance row for missing costs. Gate additive rollups with (5539)'s seen insertion in the same transaction; keep message and compaction distinct at detail ingestion and exclude cumulative session stats entirely. Attributed token counts partition existing token totals for coverage; they are never added to those totals. Rejected: cost-only daily rows joined indiscriminately to whole-model token totals, which cannot distinguish mixed provenance. Follow existing daily key/upsert shape (`wsmeta/store.go:651-664`, `harness_usage_daily.go:84-98`).

- **(5540)=a (Owner confirmed 2026-12-17):** Retain 35-day detail, preserved all-time carry, and minimum 180-day daily history plus durable seen IDs. Reject newly arriving events older than the aligned daily cutoff. Accepted late events within that horizon update daily and all-time exactly once, including after detail pruning. Rejected: indefinite durable identities/arbitrary backfill and a custom horizon. Test restart, replay after pruning, and admission boundaries.
- **(5542)=a (Owner confirmed 2026-12-17):** Preserve the existing session/telemetry layout and range/scope controls. Show a combined amount alongside a visible three-source breakdown and unmatched coverage/rate without hover, using shared rendering. Preserve distinct provider actual, Pi estimate and pricing-catalog estimate provenance. Rejected: dedicated per-source cards. No approved visual reference is currently linked; any subsequently approved reference must be linked by tracked path and compared side by side with a result capture.
  - Exact UI label mapping, clarified by lead against (5467)=a: `provider_actual` -> Provider actual (`제공자 실비용`); `pi_estimate` -> Pi estimate (`Pi 추정치`); `pricing_catalog_estimate` -> Pricing-catalog estimate (`가격표 추정치`). The third category uses exact OpenRouter catalog rates with models.dev fallback; never invert Pi-reported estimates and read-side pricing-catalog estimates.

- **(5547), technical, auto-confirmed from completeness-review autonomous findings:** Coverage partitions the existing usage token denominator (the same normalized input/output/cache-read/cache-write counts used by View D) into provider actual, Pi estimate, pricing-catalog estimate and unmatched exactly once. A present provider total, including zero, covers that event's tokens; otherwise a present Pi total covers them as Pi estimate. For events lacking either reported total, catalog-known token dimensions contribute catalog-estimate coverage and dimensions without a valid rate remain unmatched. The unmatched rate is unmatched tokens divided by total tokens; priced coverage is the complementary covered-token fraction, with the three source fractions visible separately. An empty denominator displays unavailable, never a fabricated 0% or 100%. A combined amount sums available disjoint source amounts and is marked partial if any tokens remain unmatched; no priced usage displays unavailable rather than zero. Rejected: request-count denominators and treating an unknown catalog dimension as zero-priced. This makes (5542)'s "unmatched coverage/rate" one token-based calculation shared across both surfaces, not two unrelated metrics.

- **(5548), technical, auto-confirmed from design-review autonomous finding:** Gate token-denominator contributions and cost/provenance contributions with the same durable event admission, before RAM bucket/daily folding. Preserve identity through pending batches, reconcile pending versus committed contributions, and apply replay/expiry acceptance equally to token and cost totals. Compaction tokens enter exactly once through this pipeline. Rejected: guarding only cost-table writes after existing token folding (`wsdashboard/plan_usage_token_matrix.go:276-319`), which inflates coverage on replay.
- **(5549), technical, auto-confirmed from design-review autonomous finding:** Preserve present cost events independently of positive token counts, including an explicit zero total. Replace the zero-token-only discard on cost-bearing deliveries (`wsagent/backend.go:722-724`) with separate cost/token eligibility. A cost-only event contributes its available amount but no fabricated tokens; zero-token coverage is unavailable. Retain original observation time together with durable source identity before replay, including when the wire has no timestamp (`pirpc_mapper.go:529-532`). Rejected: replay-time clocks or fresh process-local counters, which can turn expired deliveries into newly admitted spend after seen-ID expiry.

## Constraints

- Required manuals before editing (per `AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- Double-counting prevention: never sum per-message cost deltas together with cumulative `get_session_stats.data.cost`; handle retries, replay-stable event IDs, session resume, compaction usage (`compaction_end.result.usage.cost`), and counter resets idempotently.
- Preserve missing versus explicit `0` cost semantics and never mislabel `totalFromProvider: false` as provider-billed spend.
- Preserve Go 1.23.0 module compatibility and `rule.unified-test-wait-criteria`.
- Pre-`ready/` refinement: empirical capture and source-backed T0 evidence are recorded above. Storage/rollup contracts (5539)/(5541), retention/admission (5540), and existing-layout provenance display (5542) are settled. #2's `(5370)=a` settles unified totals with per-harness breakdown.
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 5161a755 (2026-11-30, commit): "T0 — wsmeta SchemaVersion stays 1 with additive CREATE TABLE IF NOT EXISTS harness_token_usage_buckets, and /rail/usage?history=1 adds an optional tokenMatrix member" — bearing: supports
- 305a8300 (2026-12-11, commit): "use a timestamp-leading partial expiry index with one identical literal non-carry predicate in the probe, fold and DELETE; the indexed LIMIT 1 probe avoids historical work" — bearing: constrains
- 45c3d0d9 (2026-12-11, commit): "Use holder sequence and original slice index for replay-stable IDs; sequence-less deliveries use a process-local atomic counter rather than inventing durable source identity." — bearing: supports
- 261205-feat-retention-180d-usage-rollup-and-compaction-native-discard (2026-12-06, commit): "Keep daily pending keys separate from source bucket keys so coalescing different projects never loses attribution; source, daily, prune and workspace deltas share the existing transaction." — bearing: constrains
- 261210-feat-context-bar-morph-and-scoped-telemetry (2026-12-11, commit): "The table comes from View D via WsUsage.tokenViewD, not a TS copy, so both surfaces sort and format identically." — bearing: supports

## Route Facts

| fact | allowed values (write one in `value` column) | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent, wsagent/audit_pirpc.go, wsmeta/store.go, wsmeta/session_usage.go, wspricing/pricing.go, frontend/src/lib/session-usage-modal.ts, session usage and telemetry APIs/UI |
| scope.surface | cross-module | exported TokenUsageDelta fields, additive wsmeta ledger and optional session/telemetry API fields across wsagent, wsmeta, wspricing, wsdashboard and frontend |
| scope.new_public_symbol | yes | additive cost and provenance fields on TokenUsageDelta and optional session/telemetry API fields plus additive SQLite ledger |
| scope.new_type_contract | yes | additive T0 SQLite spend ledger record shape plus optional cost provenance and component cost API fields |
| scope.test_surface | new-files | Go unit and integration tests for pi-rpc parsing, idempotent SQLite persistence and T0 compatibility plus frontend tests for provenance rendering named in Phase 1 verification boundary |
| complexity.reuse_points | confirmed | wsmeta additive table pattern in store.go:625-650, existing pi-rpc usage mapper, session usage modal and telemetry views |
| complexity.side_effect_risk | moderate | additive table in the shared metadata SQLite store plus runner event, API and UI propagation |
| risk.correctness | high | double-counting prevention across retries, resume, replay ids and compaction plus missing versus explicit zero cost semantics |
| risk.fit | moderate | follows existing additive T0 ledger and usage pipeline patterns while adding three provenance categories across session and telemetry surfaces |
| risk.test | moderate | coverage spans pi-rpc wire parsing, SQLite idempotency and retention, T0 legacy compatibility and frontend rendering tests |
| risk.security_or_contract | moderate | additive cross-version SQLite and API contract with provider-billed spend labeling and T0 compatibility proof |

## Phases

### Phase 1: Capture cost provenance, persist additive T0 spend ledger, and separate cost sources in UI

Extend `pi-rpc` usage parsing to retain `usage.cost` components and `totalFromProvider` (including compaction usage), propagate cost provenance through runner events into an additive T0 SQLite spend ledger (with idempotent replay/resume deduplication, retention, and daily rollups), and expose separated `provider actual`, `Pi estimate`, and `pricing-catalog estimate` figures in session usage and telemetry APIs/UI.

Implement the event/seen/daily contract in (5539)/(5541) in the existing batched flush transaction and held metadata handle, keeping all three tables outside legacy reimport. Expiry must use an indexed seek and fold/delete transaction; carry identity includes the full session/harness/account/provider/model/project/event-kind/provenance grouping, preserving distinct sources. Detail ingestion supplies provenance-attributed token counts once; read-side catalog resolution never overwrites reported provenance or adds token counts. Apply (5540)'s 35-day detail, preserved all-time carry, minimum 180-day daily/seen retention and aligned admission cutoff, testing late accepted events updating daily/all-time exactly once. Apply (5542)'s shared combined amount and visible three-source breakdown/unmatched coverage in the existing layout. #2 consumes this pipeline and owns OpenRouter card unification and expanded fallback catalog, rather than reimplementing ingestion. Remove estimate-only labeling on replaced session/telemetry summary paths while retaining their range/scope and shared View D behavior.

Under (5548)/(5549), retire the token-fold-before-durable-admission path for these usage events, preserve cost-bearing zero-token events at normalization, and retain replay-stable source identity plus original time before replay can regenerate either. Admission/reconciliation covers live RAM views, pending batches and committed token/cost totals together; no duplicate live denominator is permitted before or after flush.

Verification boundary:

- Go unit and integration tests covering `pi-rpc` wire parsing (`totalFromProvider` true/false/omitted, explicit zero vs absent, compaction events), idempotent SQLite persistence and retention without double-counting across retries/resumes, and T0 compatibility preservation with legacy readers/writers.
- Frontend tests verifying distinct rendering and labeling of `provider actual`, `Pi estimate`, and `pricing-catalog estimate` in the session usage modal and telemetry views.
- Under (5547), verify the combined amount from disjoint sources, provider-total preference including explicit zero, no double counting, source fractions summing with unmatched to the full token denominator, partial catalog dimensions, fully unmatched and empty windows. Assert the breakdown and unmatched token count/rate are visible without hover in both session and telemetry layouts; exercise existing range/scope controls. These checks cover the combined amount and unmatched coverage/rate required by (5542).
- Verify atomic event/seen/daily/carry writes, mixed provenance partitioning, unchanged legacy tables and reimport survival; exercise durable replay after restart and detail pruning using original event identity/time. Extend all locale tables required by the existing key-parity contract. Compare any subsequently approved visual reference side by side with a result capture.
- Test (5548)/(5549) across live duplicate delivery, flush retries, restart and detail pruning: both token denominators and costs remain unchanged on replay; compaction is counted exactly once; missing-timestamp replay retains original time even after seen-ID expiry; cost-only events including explicit zero survive normalization and display available amounts with unavailable token coverage.

### Result (c0d75771e89a) - 2026-12-18

Pi message and compaction events retain source identity, original time, nullable costs and provenance. Provider totals, including explicit zero, take precedence. Components remain informational and cumulative session statistics never enter the ledger. The same event admission governs token and cost projections through pending writes, retries, restart and replay. Indexed pruning retains 35 days of detail, all-time carry and at least 180 days of daily totals and seen IDs.

The three additive tables remain outside `keyedTables` with schema version 1 and unchanged legacy token columns (T0, `wsmeta/store.go:43,234–251,665–721,901–910` and `wsmeta/import.go:128–132`). Session and telemetry views share the combined amount, three source amounts and token fractions, and unmatched coverage. Catalog pricing applies only to residual dimensions. Expanded OpenRouter catalog support remains in stage 2.

**Verification**

- SDK verification passed on Node and Electron. The daemon compiled. Focused mapper, admission, projection, retention and compatibility tests passed, as did the short dashboard suite (1,319 unrelated skips), Go and JS wait ratchets, Windows static guards and locale parity across 11 tables.
- Frontend build, asset check and verification passed (6,848 tests passed, 6 optional skips). Both Chromium usage tests passed without skips. Inspected desktop and narrow captures for the partial total and visible 10/20/30/40% source and unmatched split. No approved visual reference was linked.
- After FIT-01, daemon compilation, focused tests and five race runs across `wsagent`, `wsmeta` and `wsdashboard`, both Go static guards and diff checks passed with zero warnings or skips.
- The earlier short core run passed for `wsmeta`, `wspricing` and `wspiruntime` but failed in `wsagent` (61 skips and 33 expected compaction warnings across the run). The lead excluded pre-existing harness-name findings in `compaction_window.go` and `runner_create.go`, two archive discovery timeouts in `shard_scan_test.go` and unused `js.settings.appearance.badge.s0` through `s7` keys on the base.

**Independent review**

`pre_review: full` CLEAR across `6662f796075f..c0d75771e89a`. Lead R1 (`bdff01fa-01-findings.md`, through `be35489ffdde`) requested FIT-01. Commit `c0d75771e89a3ea3f970fcbe08803d1ce41e43c3` propagates the registered source-event policy through the runner and dashboard bridge, preserves normalized harness identity and uses the resolved slot policy for ephemeral delivery and completion. Lead R2 (`f61efcbb-01-findings.md`) covered all 11 repair files and confirmed closure with zero Critical or Important findings.

The lead deferred six Minor follow-ups. FIT-02 covers shared cost normalization, FIT-03 covers frontend reducer parity, FIT-04 covers SQL plan helper reuse, TEST-01 covers expiry while pending, TEST-R2-01 covers a bridge conversion test and FIT-05 covers the shared fake-process fixture.
