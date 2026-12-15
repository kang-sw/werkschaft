---
title: pi-rpc·OpenRouter 실제 API 소모 금액 원장 기록 및 출처 구분
related:
  261216-feat-unified-model-selector-and-overlay-expansion: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261216-feat-pirpc-openrouter-model-catalog-refresh: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
---

# Persist Pi-RPC and OpenRouter Provider-Reported Spend with Provenance Separation

## Background

During dogfooding of `pi-rpc` with OpenRouter (2026-12-16), session usage cost was not displayed or recorded for OpenRouter models. Because OpenRouter routes dynamically across upstream providers at variable prices, recording actual API-reported spend is materially more accurate and actionable than relying solely on `tokens * default catalog rate` estimates.

Verified codebase evidence:

- Session usage cost estimation (`agents-plugin-tool/internal/wspricing/pricing.go:42-87`, `wspricingcache/catalog.go:18-95`) multiplies tokens by built-in + 24h-cached `models.dev` rates and explicitly rejects `openrouter/...` prefixes (`pricing.go:42-68`), leaving OpenRouter tokens in `UnpricedTokens` so the session modal renders `"—"` (`agents-plugin-tool/frontend/src/lib/session-usage-modal.ts:337-343`).
- On the wire, `pi-rpc` already emits `usage.cost.total`, component costs (`input`, `output`, `cacheRead`, `cacheWrite`), a provenance boolean `usage.cost.totalFromProvider`, compaction usage (`compaction_end.result.usage.cost`), and cumulative session `get_session_stats.data.cost` (`agents-plugin-tool/internal/wsagent/testdata/pi-compaction-probe.jsonl:4,9,13`, `pi-abort-resume.jsonl:6,25`).
- `pirpc_mapper.go:95-111,521-580,688-735` currently parses only `usage.cost.total` into live `UsageCost.USD` (without setting `Estimate`, losing `totalFromProvider` and component costs) and writes `cost_usd` to audit bodies (`audit_pirpc.go:281-307`). Meanwhile, `TokenUsageDelta` (`wsagent/backend.go:670-688`) and SQLite token tables (`session_token_usage_turns`, `harness_token_usage_buckets`, `harness_token_usage_daily` in `wsmeta/store.go:611-664`) have no cost columns, so Pi-reported cost never enters the session token ledger or telemetry rollups.
- Separate account-level OpenRouter spend (`/api/v1/key`, `/api/v1/credits`, 10m debounce, `openrouter_balance_buckets` in `wscred/openrouter_usage.go:14-47` and `wsmeta/store.go:577`) and native `werk` cost aggregates (`werk_model_usage.cost_usd` in `wsmeta/store.go:542-570`) exist independently.

## Decisions

- **(4566)=a (Owner confirmed 2026-12-16):**
  1. Run a one-time empirical capture of `pi` v1.5.2 against a real OpenRouter call before `ready/` promotion to verify whether `pi` emits `usage.cost.totalFromProvider: true` with actual routed OpenRouter charges (and if not, settle the fallback path — e.g., OpenRouter generation/response ID lookup or upstream fix — during Office refinement).
  2. Persist per-turn / per-session reported cost and provenance (`totalFromProvider`, optional component costs, distinguishing missing vs explicit zero) via a **pure T0** additive SQLite ledger and optional API fields without bumping the SQLite schema version or altering legacy token-ledger columns.
  3. Separate cost provenance explicitly in API responses and dashboard/telemetry UI into three distinct categories: **Provider-reported actual spend** (`totalFromProvider: true`), **Pi-reported estimate** (`totalFromProvider: false`), and **Catalog estimate** (`models.dev` × tokens).
  - *Rejected:* Adding `openrouter/<provider>/<model>` first-party catalog price fallback in `wspricing` (Option `b`) — rejected so OpenRouter routed spend stays grounded in actual API-reported cost rather than potentially misleading first-party catalog estimates.
  - *Rejected:* Bumping the SQLite schema version (triggers old-reader refusal at `agents-plugin-tool/internal/wsmeta/store.go:243-244`, creating an unnecessary T3 boundary).
- **Compatibility tier:** **T0 transparent** (additive SQLite table following `wsmeta/store.go:625-650` + optional JSON API fields + unchanged legacy `session_token_usage_turns` and schema version; old binaries ignore the additive table and optional fields without data loss; exact source-backed T0 scenario proof to be finalized at `ready/` promotion).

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
- Pre-`ready/` refinement in the Office session: complete the one-time empirical `pi` v1.5.2 OpenRouter `totalFromProvider` capture, settle exact additive SQLite table schema / retention / daily rollup columns, decide whether native `werk` `CostUSD` unifies into the same provenance display, and finalize session-usage / telemetry UI layout.

## Phases

### Phase 1: Capture cost provenance, persist additive T0 spend ledger, and separate cost sources in UI

Extend `pi-rpc` usage parsing to retain `usage.cost` components and `totalFromProvider` (including compaction usage), propagate cost provenance through runner events into an additive T0 SQLite spend ledger (with idempotent replay/resume deduplication, retention, and daily rollups), and expose separated provider-reported spend, Pi-reported estimate, and catalog estimate figures in session usage and telemetry APIs/UI.

Verification boundary:

- Go unit and integration tests covering `pi-rpc` wire parsing (`totalFromProvider` true/false/omitted, explicit zero vs absent, compaction events), idempotent SQLite persistence and retention without double-counting across retries/resumes, and T0 compatibility preservation with legacy readers/writers.
- Frontend tests verifying distinct rendering and labeling of provider-reported spend, Pi-reported estimate, and catalog estimate in the session usage modal and telemetry views.
