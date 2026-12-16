---
title: OpenRouter 사용량·Pi 하네스 통합 집계 및 비-3사 폴백 단가 카탈로그
---

# Unified OpenRouter Usage Aggregation (Pi + Werk) and Fallback Pricing Catalog

## Background

When OpenRouter models (such as `openrouter/deepseek/deepseek-v4.1-flash-1214`) run through the `pi` (`pi-rpc`) harness, two gaps prevent accurate spend visibility in the Werkschaft Dashboard usage panels:

1. **Pi OpenRouter usage is omitted from the OpenRouter/Werk spend card:** `agents-plugin-tool/internal/wsagent/pirpc_mapper.go:566-577` parses positive `message_end` `u.Cost.Total` into `wslive.UsageCost`, but `conv.emitTokenUsages` (`agents-plugin-tool/internal/wsagent/runner_events.go:501-540`) and dashboard wiring (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:200-226`) forward only `TokenUsageDelta` (`agents-plugin-tool/internal/wsagent/backend.go:671-691`) without provider or cost fields. Only the separate Werk path (`agents-plugin-tool/internal/werk/responses.go:77-78,811-815,848-853`, `agents-plugin-tool/internal/wsdashboard/plan_usage_werk.go:23-50,129-149`) persists `CostUSD` into the OpenRouter/Werk usage card.
2. **Main token matrix reports `$0` / `—` and `0.0%` priced coverage for non-big-3 / OpenRouter models:** `agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go:45-64,274-295` and `agents-plugin-tool/internal/wsmeta/session_usage.go:13-29` do not store direct provider cost, and `agents-plugin-tool/internal/wspricing/pricing.go:42-69,108-137` restricts catalog matching and `models.dev/api.json` imports (`agents-plugin-tool/internal/wspricingcache/catalog.go:18-23,102-130`) strictly to `anthropic`, `openai`, and `google` families. As a result, Pi OpenRouter rows show as unmatched (`unmatchedModelRows`, `usage-token-view-d.js:159-188`), leaving `pricedTokens = 0` and coverage at `0.0%`.

## Decisions

- **(5370) Unified OpenRouter aggregation with additive per-harness (`pi` / `werk`) breakdown:** Confirmed by Owner (`(5370)=a`). Persist and display unified OpenRouter totals alongside additive per-harness (`pi` / `werk`) breakdowns so tooltips and per-model breakdowns clearly show each harness's spend and token share. *Rejected:* reusing `(provider, account_key, model)` with no harness attribution.
- **(5371) OpenRouter-centric card copy and full per-model summary table:** Confirmed by Owner (`(5371)=a`). Reframe the OpenRouter/Werk usage card copy around OpenRouter (retaining Werk OpenAI as a secondary badge) and add a full per-model summary table showing model, cost, tokens, request count, and share, where clicking a model row filters or pins the chart. *Rejected:* keeping only the top-4-plus-other donut chart without a full table; adding a 7d/30d/all-time range selector in this ticket (deferred).
- **(5372) Direct provider-billed cost first, Pi estimate fallback tagged:** Confirmed by Owner (`(5372)=a`). Prefer OpenRouter's direct-billed `cost` (`direct`) whenever provided; when unavailable (`totalFromProvider=false`), include Pi catalog estimates in totals while explicitly tagging cost provenance in metadata and UI. *Rejected:* summing only verified provider `usage.cost` as `$` and treating unverified rows as `$0`.
- **(5376) Main token-matrix fallback pricing via optimistic OpenRouter `/api/v1/models` 24h cache + relaxed `models.dev` family filter:** Confirmed by Owner (`(5376)=a`). For token-matrix rows lacking `direct` cost, combine an optimistic 24-hour cached fetch of OpenRouter's public `/api/v1/models` pricing catalog (reusing the pattern in `agents-plugin-tool/internal/wsdashboard/voice_openrouter_models.go:155-190`) with relaxing `models.dev/api.json` parsing beyond the `anthropic`/`openai`/`google` filter. Degrade silently to existing cache or unmatched on offline/network failure, and clearly separate `direct` (실제), `catalog-estimate` (추정), and `unmatched` (미일치) provenance in coverage calculations and UI badges. *Rejected:* relaxing only `models.dev/api.json` without OpenRouter `/api/v1/models`; persisting `direct` cost only without fallback catalog pricing for unmatched rows.
- **Compatibility tier: T0 (transparent):** All additions (`harness`, direct cost, and cost provenance fields on usage deltas/persisted records/API responses, plus read-side fallback pricing catalog) are additive and optional; older binaries ignore unknown JSON fields and continue reading prior usage files without data loss.

## Constraints

- Follow matching manuals from `AGENTS.md`: `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, and `ai-docs/manuals/live-ui-workflow.md`.
- **No hot-path network blocking:** The 24-hour OpenRouter `/api/v1/models` and `models.dev/api.json` catalog refreshes must run optimistically off hot interactive request paths and fail silently without surfacing errors or stalling `/rail/usage` or dashboard startup.
- **No double-counting:** Direct provider cost (`direct`) is authoritative; catalog fallback pricing (`catalog-estimate`) applies only to tokens/rows without direct cost, computing from input, output, cache-read, and cache-write token dimensions and never adding on top of a direct total.
- **Honest coverage accounting:** Token-matrix coverage must distinguish direct-billed cost from catalog-estimated cost so a catalog match is never presented as verified provider billing.
- **Deferred out of scope:** Adding a 7d / 30d / all-time range switcher UI on the OpenRouter card (deferred from `(5371)` option c).
- Keep all UI strings localized in both `agents-plugin-tool/internal/wsi18n/tables/en.json` and `ko.json`.

## Phases

### Phase 1: Unify Pi + Werk OpenRouter usage, persist direct cost & provenance, and add fallback pricing catalog

- **Usage plumbing & persistence (T0 additive):**
  - Extend `TokenUsageDelta` (`agents-plugin-tool/internal/wsagent/backend.go:671-691`), Pi `message_end` mapping (`agents-plugin-tool/internal/wsagent/pirpc_mapper.go:490-540,566-577`), `conv.emitTokenUsages` (`agents-plugin-tool/internal/wsagent/runner_events.go:501-540`), dashboard callback wiring (`agents-plugin-tool/cmd/ws-mcp/dashboard.go:200-226`), `HarnessTokenUsageDelta` (`agents-plugin-tool/internal/wsdashboard/plan_usage_token_matrix.go:45-64,274-295`), and persisted `wsmeta` session usage records (`agents-plugin-tool/internal/wsmeta/session_usage.go:13-29`) with optional additive `provider`, `harness`, direct `cost_usd`, and cost provenance (`direct` vs `estimate`) fields.
  - Feed Pi OpenRouter turns into the OpenRouter usage store (`agents-plugin-tool/internal/wsdashboard/plan_usage_werk.go:23-50,129-149,160-164,221-228`) with additive `harness` (`pi` / `werk`) attribution and cost provenance, preserving existing Werk OpenAI/OpenRouter records transparently.
- **Pricing catalog fallback (`internal/wspricing` & `internal/wspricingcache`):**
  - Relax `internal/wspricing/pricing.go:42-69,108-137` so `models.dev/api.json` imports non-big-3 provider families and `Catalog.Match` resolves `<provider>/<slug>` and `openrouter/<vendor>/<slug>` cleanly.
  - Add an optimistic 24h-cached public OpenRouter `/api/v1/models` pricing fetcher alongside `internal/wspricingcache/catalog.go:18-23,102-130` (reusing the pricing-map parsing approach in `voice_openrouter_models.go:155-190`) with silent offline/error fallback.
  - Update token-matrix cost resolution (`plan_usage.go:1182-1187`, `plan_usage_token_matrix.go`) to apply direct cost first, fall back to OpenRouter / `models.dev` catalog estimates only when direct cost is absent, and expose separate `direct`, `estimated`, and `unmatched` totals/provenance.
- **Dashboard Usage UI & i18n:**
  - Update the OpenRouter usage card copy to center on OpenRouter (keeping Werk OpenAI as a secondary badge), show per-harness (`pi` / `werk`) breakdown in tooltips/model details, display cost provenance tags (`실제 / 추정 / 미일치` and English equivalents), and add the full per-model summary table (model, cost, tokens, requests, share) with click-to-filter/pin chart interaction.
  - Update `agents-plugin-tool/internal/wsdashboard/assets/usage-token-view-d.js:159-188` (and matching styles/i18n tables) to render direct vs estimated vs unmatched provenance clearly.
- **Verification:**
  - Add unit tests in `internal/wspricing`, `internal/wspricingcache`, `internal/wsagent`, `internal/wsmeta`, and `internal/wsdashboard` covering: additive T0 round-trip with legacy JSON files, Pi `direct` vs `estimate` cost forwarding, OpenRouter `/api/v1/models` parse + offline silent fallback, no double-counting when direct cost exists, per-harness (`pi` + `werk`) aggregation, and token-matrix coverage math.
  - Run `go test -race` on affected Go packages plus frontend/UI checks per `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`.
