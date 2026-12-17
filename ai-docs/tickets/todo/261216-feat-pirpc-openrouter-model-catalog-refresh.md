---
title: pi-rpc·OpenRouter 모델 카탈로그 갱신 및 컴포저 새로고침
related:
  261216-feat-unified-model-selector-and-overlay-expansion: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261216-feat-pirpc-openrouter-actual-cost-ledger: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover: landed runtime cutover replacing standalone Bun pi CLI with embedded pi-mux-host.mjs
---

# Refresh Pi-RPC and OpenRouter Model Catalogs and Expose Composer Reload

## Background

During dogfooding of `pi-rpc` with OpenRouter (2026-12-16), a brand-new OpenRouter model released the same day was missing from the model dropdown, even though typing the model string directly worked (direct input splits `openrouter/<vendor>/<model>` into `--provider openrouter --model <vendor>/<model>`).

Verified post-cutover codebase evidence (2026-12-17):

- Following `261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover` (`.done/`), the standalone managed Bun `pi` CLI binary and `wspiruntime/manifest.go` downloader are retired. `PiRPCBackend.Choices` (`agents-plugin-tool/internal/wsagent/pirpc.go:334-462`) probes the embedded Node/Electron SDK bundle (`wspiruntime/sdk.go:18-24`, `manager.go:17` pinned `@earendil-works/pi-coding-agent@1.5.2`, `pi-mux-host.mjs`) over NDJSON `--stdio` using `get_available_models` (10s timeout) behind a 5-minute per-Pi-home memory cache (`pirpc.go:250-253, 301`) and Support's 5-minute choices cache (`support.go:42-43`, 30s on failure).
- The bundled RPC surface (`scripts/pi-sdk-poc/rpc-session.mjs:102-106`) exposes 14 allowlisted commands and has **no** catalog refresh/update command, and `POST /support/choices/refresh` (`support.go:1044-1071`, `support_refresh.go:21-107`) clears only Werkschaft's Go/browser memory caches (`ClearPiRPCChoices`, `pirpc.go:313-321`) before re-probing the unchanged bundled static/`models-store.json` catalog.
- Meanwhile, the same `internal/wsagent` package already implements credential-free HTTP discovery against `https://openrouter.ai/api/v1/models` in `WerkBackend.openRouterChoices` / `parseWerkModels` (`agents-plugin-tool/internal/wsagent/werk_models.go:25-28, 203-244, 267-297`; 15s timeout, 32 MiB cap, `tools` capability filter, `reasoning`/`include_reasoning` -> `Thinking` derivation).
- Browser combobox `choicesData` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-combobox.js:36-37`) has no time-based TTL and stays cached indefinitely until manual reload or `ws-account-changed`.
- Settings Tier Routing (`dashboard-settings-tiers.js:321`) and Capability Tier Matrix (`dashboard-settings-tier-matrix.js:263`) expose a "Reload Models" button wired to `POST /support/choices/refresh`, whereas the composer "Model & Effort" popover has no refresh button.

## Decisions

- **(4565)=a (Owner confirmed 2026-12-16) & (5474)=a (Owner confirmed 2026-12-17, superseding the retired `pi update --models` mechanism):**
  1. **Go-side direct OpenRouter `/api/v1/models` merge into `pi-rpc` choices:** Reuse the credential-free OpenRouter `/api/v1/models` fetcher and tool-capability / thinking parser from `internal/wsagent/werk_models.go` to fetch current OpenRouter models during `PiRPCBackend.Choices` (and forced `POST /support/choices/refresh`) and merge discovered `openrouter/<vendor>/<model>` entries with the bundled `get_available_models` probe results. Deduplicate by canonical model ID (preserving richer bundled metadata when an ID exists in both), so same-day OpenRouter releases appear immediately without calling a non-existent `pi` CLI.
  2. **Composer refresh button:** Add a manual model-refresh control inside the composer "Model & Effort" popover calling `POST /support/choices/refresh` with loading and error feedback (localized across all locale tables), matching existing Settings reload controls.
  3. **Browser `choicesData` TTL:** Add bounded 5-minute time-based TTL expiry (matching Go backend `choicesTTL = 5 * time.Minute` in `support.go:42-43`) to browser `choicesData` (`dashboard-settings-combobox.js`) so long-lived dashboard tabs refresh stale catalogs automatically on next open/load while preserving event-driven invalidation (`ws-account-changed`, manual refresh).
  4. **Empirical bundled-host verification:** Verify during implementation/testing (paired with the OpenRouter cost-ledger capture where convenient) that an unlisted/newly merged `openrouter/<vendor>/<model>` ID runs cleanly through the bundled `pi-mux-host.mjs` host (not only the retired Bun CLI).
  - *Rejected:* Invoking `node pi-mux-host.mjs --print update --models` (`(5474)=b`: depends on `pi.dev` catalog propagation lag and risks unintended npm self-update behavior if CLI args drift); combining direct OpenRouter merge and `--print update --models` (`(5474)=c`: redundant operational surface); adding only a composer refresh button + browser TTL without updating backend OpenRouter discovery (originally rejected under `(4565)=a`).
- **Compatibility tier:** T0 transparent — existing `POST /support/choices/refresh` and `GET /support/choices` HTTP contracts remain backward-compatible; older clients ignore optional response additions.

## Constraints

- Required manuals before editing (per `AGENTS.md` `### Implementation Conventions`):
  - `ai-docs/manuals/shipped-surface-boundary.md`
  - `ai-docs/manuals/release-compatibility.md`
  - `ai-docs/manuals/performance.md`
  - `ai-docs/manuals/testing.md`
  - `ai-docs/manuals/config-settings-ui.md`
  - `ai-docs/manuals/dashboard-style.md`
  - `ai-docs/manuals/frontend-authoring.md`
  - `ai-docs/manuals/live-ui-workflow.md`
- **Bounded, non-blocking OpenRouter fetch & offline fallback:** OpenRouter HTTP discovery must reuse `werkModelsTimeout` (15s) and `maxModelList` (32 MiB), respect Support's concurrent refresh coalescing (`support_refresh.go`), never block other harnesses or fail `PiRPCBackend.Choices` when OpenRouter HTTP fails/times out (degrade cleanly to the bundled `get_available_models` results and existing cached choices). Note that `pi-mux-host.mjs` rejects `--offline` (`rpc-session.mjs:43`) and `wspiruntime/host.go:40` strips `PI_OFFLINE`, so offline resilience is strictly Go-side graceful degradation to bundled/cached choices.
- **Tool-capable filtering & clean merge:** Apply the `tools` parameter filter and `reasoning`/`include_reasoning` -> `Thinking` mapping from `werk_models.go` (`parseWerkModels`) to OpenRouter entries merged into `pi-rpc`, avoiding non-tool models that cannot run an agent loop.
- **11-locale i18n parity:** Add composer refresh button label/tooltip/loading/error copy across all locale tables in `agents-plugin-tool/internal/wsi18n/tables/*.json`.
- **Go & test hygiene:** Preserve Go 1.23.0 module compatibility and `rule.unified-test-wait-criteria` (unified wait helpers, OS/CI static guards, no raw sleeps or per-test JS timeouts).

## Phases

### Phase 1: Merge OpenRouter `/api/v1/models` into `pi-rpc` choices, add browser choices TTL, and add composer refresh trigger

1. **Backend OpenRouter merge (`agents-plugin-tool/internal/wsagent/`):** Extract/share the credential-free OpenRouter `/api/v1/models` fetch and `tools`/thinking parser from `werk_models.go` and wire it into `PiRPCBackend.Choices` / `POST /support/choices/refresh` (`pirpc.go`, `support_refresh.go`, `support_listing.go`) with clean canonical-ID deduplication (`openrouter/<id>`), bounded timeout/size cap, refresh coalescing, and non-blocking fallback to bundled `get_available_models` on network/HTTP error.
2. **Browser cache TTL (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-combobox.js`):** Track fetch timestamp on `choicesData` and expire entries after 5 minutes (matching backend `choicesTTL`), while keeping existing manual refresh and `ws-account-changed` invalidation intact.
3. **Composer popover reload button (`dashboard-harness-popover.js` / composer model popover + `internal/wsi18n/tables/*.json`):** Expose a manual reload models button inside the composer "Model & Effort" popover wired to `POST /support/choices/refresh` with loading spinner/disabled state, error feedback, and live dropdown refresh on completion.

Verification boundary:

- Go unit tests in `internal/wsagent` covering shared OpenRouter `/api/v1/models` fetch + merge into `PiRPCBackend.Choices` (deduplication preferring bundled metadata, filtering non-tool models, thinking derivation, forced refresh cache clearing, concurrent refresh coalescing, and non-blocking network error/timeout fallback without degrading other harnesses).
- Empirical verification note/check confirming an OpenRouter model ID outside the static bundle executes cleanly through the bundled `pi-mux-host.mjs` host (without paid spend in automated CI tests; mocked HTTP server in unit tests).
- Frontend/unit/browser verification (`node frontend/build.mjs`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `internal/frontendcontract`, targeted tests) covering browser `choicesData` 5-minute TTL expiration, composer popover refresh loading/success/error states, and 11-locale parity.
