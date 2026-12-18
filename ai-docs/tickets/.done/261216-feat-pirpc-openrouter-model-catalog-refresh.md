---
title: pi-rpc·OpenRouter 모델 카탈로그 갱신 및 컴포저 새로고침
blocked-by:
  - 261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover
related:
  261216-feat-unified-model-selector-and-overlay-expansion: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261216-feat-pirpc-openrouter-actual-cost-ledger: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover: landed runtime cutover replacing standalone Bun pi CLI with embedded pi-mux-host.mjs
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 9e1aeb46bc261227
sage-review-completeness-reviewed: 9e1aeb46bc261227
completed: 2026-12-18
---

# Refresh Pi-RPC and OpenRouter Model Catalogs and Expose Composer Reload

## Background

During dogfooding of `pi-rpc` with OpenRouter (2026-12-16), a brand-new OpenRouter model released the same day was missing from the model dropdown, even though typing the model string directly worked (direct input splits `openrouter/<vendor>/<model>` into `--provider openrouter --model <vendor>/<model>`).

Verified post-cutover codebase evidence (2026-12-17):

- Following `261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover` (`.done/`), the standalone managed Bun `pi` CLI binary and `wspiruntime/manifest.go` downloader are retired. `PiRPCBackend.Choices` (`agents-plugin-tool/internal/wsagent/pirpc.go:334-462`) probes the embedded Node/Electron SDK bundle (`agents-plugin-tool/internal/wspiruntime/sdk.go:18-24`, `agents-plugin-tool/internal/wspiruntime/manager.go:17` pinned `@earendil-works/pi-coding-agent@1.5.2` (`agents-plugin-tool/scripts/pi-sdk-poc/manifest.json:51`), `pi-mux-host.mjs`) over NDJSON `--stdio` using `get_available_models` (10s timeout) behind a 5-minute per-Pi-home memory cache (`pirpc.go:250-253, 301`) and Support's 5-minute choices cache (`support.go:42-43`, 30s on failure).
- The bundled RPC surface (`agents-plugin-tool/scripts/pi-sdk-poc/rpc-session.mjs:102-106`) exposes 14 allowlisted commands and has **no** catalog refresh/update command, and `POST /support/choices/refresh` (`support.go:1044-1071`, `support_refresh.go:21-107`) clears only Werkschaft's Go/browser memory caches (`ClearPiRPCChoices`, `pirpc.go:313-321`) before reissuing the bundled `get_available_models` probe, since no host catalog refresh/update command exists.
- Meanwhile, the same `internal/wsagent` package already implements credential-free HTTP discovery against `https://openrouter.ai/api/v1/models` in `WerkBackend.openRouterChoices` / `parseWerkModels` (`agents-plugin-tool/internal/wsagent/werk_models.go:25-28, 203-244, 267-297`; 15s timeout, 32 MiB cap, `tools` capability filter, `reasoning`/`include_reasoning` -> `Thinking` derivation).
- Browser combobox `choicesData` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-combobox.js:36-37`) has no time-based TTL and stays cached indefinitely until manual reload or `ws-account-changed`.
- Settings Tier Routing (`dashboard-settings-tiers.js:330, 587`) and Capability Tier Matrix (`dashboard-settings-tier-matrix.js:263`) expose a "Reload models" button wired to `POST /support/choices/refresh`, whereas the composer "Model · reasoning effort" popover has no refresh button.

## Decisions

- **(5506) [technical]:** Run bundled and OpenRouter discovery concurrently under Support's existing 15-second listing deadline, retaining successful bundled results on HTTP timeout. Rejected: sequential 10-second probe plus 15-second HTTP fetch, which can exceed the listing budget and lose useful partial results. Keep unrelated harness refresh progress independent.
- **(5507) [technical]:** For newly merged Pi OpenRouter entries, require explicit tool support in supported_parameters; absent/empty capability metadata is unknown and is not sufficient for admission. Rejected: treating unknown capability as tool-capable. Leave Werk's existing permissive parser behavior unchanged and test absent/empty capability cases in the Pi merge filter.

- **(5486) [announced]:** Require the landed Pi SDK cutover `261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover` in `blocked-by`, rather than a soft relation alone. Confirmed (5474)=a explicitly depends on its bundled `pi-mux-host.mjs` probe; its `.done/` Result records the Bun downloader retirement. This preserves dispatch gating for the confirmed runtime premise.

- **(4565)=a (Owner confirmed 2026-12-16) & (5474)=a (Owner confirmed 2026-12-17, superseding the retired `pi update --models` mechanism):**
  1. **Go-side direct OpenRouter `/api/v1/models` merge into `pi-rpc` choices:** Reuse the credential-free OpenRouter `/api/v1/models` fetcher and tool-capability / thinking parser from `internal/wsagent/werk_models.go` to fetch current OpenRouter models during `PiRPCBackend.Choices` (and forced `POST /support/choices/refresh`) and merge discovered `openrouter/<vendor>/<model>` entries with the bundled `get_available_models` probe results. Deduplicate by canonical model ID (preserving richer bundled metadata when an ID exists in both), so same-day OpenRouter releases appear immediately without calling a non-existent `pi` CLI.
  2. **Composer refresh button:** Add a manual model-refresh control inside the composer "Model · reasoning effort" popover calling `POST /support/choices/refresh` with loading and error feedback (localized across all locale tables), matching existing Settings reload controls.
  3. **Browser `choicesData` TTL:** Add bounded 5-minute time-based TTL expiry (matching Go backend `choicesTTL = 5 * time.Minute` in `support.go:42-43`) to browser `choicesData` (`dashboard-settings-combobox.js`) so long-lived dashboard tabs refresh stale catalogs automatically on next open/load while preserving event-driven invalidation (`ws-account-changed`, manual refresh).
  4. **Empirical bundled-host verification:** Verify during implementation/testing (optionally sharing the capture session with the OpenRouter cost-ledger ticket, but independently mandatory for this phase) that an unlisted/newly merged `openrouter/<vendor>/<model>` ID runs cleanly through the bundled `pi-mux-host.mjs` host (not only the retired Bun CLI).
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
- **Bounded, non-blocking OpenRouter fetch & offline fallback:** OpenRouter HTTP discovery must reuse `werkModelsTimeout` (15s) and `maxModelList` (32 MiB), respect Support's concurrent refresh coalescing (`support_refresh.go`), never block other harnesses or fail `PiRPCBackend.Choices` when OpenRouter HTTP fails/times out (degrade cleanly to the bundled `get_available_models` results and existing cached choices). Note that `pi-mux-host.mjs` rejects `--offline` (`agents-plugin-tool/scripts/pi-sdk-poc/rpc-session.mjs:43`) and `agents-plugin-tool/internal/wspiruntime/host.go:40` strips `PI_OFFLINE`, so offline resilience is strictly Go-side graceful degradation to bundled/cached choices.
- **Tool-capable filtering & clean merge:** Apply the `tools` parameter filter and `reasoning`/`include_reasoning` -> `Thinking` mapping from `werk_models.go` (`parseWerkModels`) to OpenRouter entries merged into `pi-rpc`, avoiding non-tool models that cannot run an agent loop.
- **11-locale i18n parity:** Add composer refresh button label/tooltip/loading/error copy across all locale tables in `agents-plugin-tool/internal/wsi18n/tables/*.json`.
- **Go & test hygiene:** Preserve Go 1.23.0 module compatibility and `rule.unified-test-wait-criteria` (unified wait helpers, OS/CI static guards, no raw sleeps or per-test JS timeouts).
- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Decisions

- 0be67ed38 (2026-12-16, commit): "Owner confirmed all three recommended directions in Home chat ((4564)=a shared TS model picker + right-expanding overlay, (4565)=a pi update --models on refresh + composer reload + browser TTL, (4566)" — bearing: supports
- 7b5143ad9 (2026-11-29, commit): "The catalog is memory-only: 10-minute TTL for live results, 30-second TTL for the curated fallback so a dead upstream is not hammered. The base URL and HTTP client are injectable via voiceBaseURLs and" — bearing: supports
- 804b4ec18 (2026-11-23, commit): "pickers is an additive key of GET /support/choices; older consumers ignore it." — bearing: supports
- c50996db4 (2026-12-17, commit): "Post-Pi-SDK cutover retired the standalone Bun pi binary and wspiruntime/manifest.go downloader; Owner confirmed (5474)=a to merge credential-free OpenRouter /api/v1/models discovery (reusing werk_mod" — bearing: supports
- 5a63a1149 (2026-12-16, commit): "Fresh hosted Pi workers and standard leads require the existing shard admission path. Sampling slot generations on each admission keeps sign-ins fenced independently of the optional ACP setting. A sha" — bearing: supports
- 4a4b2bd70 (2026-11-22, commit): "Owner-approved item (2172)=a: split dashboard-settings.js cleanly by role with zero behavior change." — bearing: supports
- 967e31b33 (2026-12-06, commit): "Phase 1 of 261205-feat-unified-composer-harness-model-popover: reuse the adapter-driven rail hero in a fixed body portal and one composer trigger; retain existing wire routes (T0)." — bearing: supports
- 08667e9d7 (2026-12-12, commit): "Implement authorized T0 additive POST /support/choices/refresh without changing GET or ChoiceLister contracts." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsagent/pirpc.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-combobox.js, agents-plugin-tool/internal/wsi18n/tables/*.json |
| scope.surface | cross-module | internal/wsagent, internal/wsdashboard/assets, internal/wsi18n |
| scope.new_public_symbol | no | reuses parseWerkModels and existing ChoiceLister; no new exported symbol named |
| scope.new_type_contract | no | reuses ModelChoice and existing T0 support choices routes |
| scope.test_surface | new-files | extend pirpc_test.go and frontend verify harnesses; add focused merge/cache/popover regression test files as needed for the required new coverage |
| complexity.reuse_points | confirmed | agents-plugin-tool/internal/wsagent/werk_models.go parseWerkModels; dashboard-settings-combobox.js reloadModels |
| complexity.side_effect_risk | moderate | PiRPCBackend.Choices gains bounded outbound OpenRouter fetch and browser choices TTL expiry |
| risk.correctness | moderate | canonical-ID merge dedup, TTL expiry, refresh state transitions |
| risk.fit | low | reuses existing OpenRouter parser, refresh route, and Settings reload control pattern |
| risk.test | moderate | mocked HTTP unit tests, browser TTL and popover state tests, 11-locale parity |
| risk.security_or_contract | moderate | adds OpenRouter entries to shared choices response; T0 backward-compatible and credential-free fetch |

## Phases

### Phase 1: Merge OpenRouter `/api/v1/models` into `pi-rpc` choices, add browser choices TTL, and add composer refresh trigger

1. **Backend OpenRouter merge (`agents-plugin-tool/internal/wsagent/`):** Extract/share the credential-free OpenRouter `/api/v1/models` fetch and `tools`/thinking parser from `werk_models.go` and wire it into `PiRPCBackend.Choices` / `POST /support/choices/refresh` (`pirpc.go`, `support_refresh.go`, `support_listing.go`) with clean canonical-ID deduplication (`openrouter/<id>`), bounded timeout/size cap, refresh coalescing, and non-blocking fallback to bundled `get_available_models` on network/HTTP error.
2. **Browser cache TTL (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-combobox.js`):** Track fetch timestamp on `choicesData` and expire entries after 5 minutes (matching backend `choicesTTL`), while keeping existing manual refresh and `ws-account-changed` invalidation intact.
3. **Composer popover reload button (`dashboard-harness-popover.js` / composer model popover + `internal/wsi18n/tables/*.json`):** Expose a manual reload models button inside the composer "Model · reasoning effort" popover wired to `POST /support/choices/refresh` with loading spinner/disabled state, error feedback, and live dropdown refresh on completion.

- Composer refresh integration: after the refresh POST, reload the composer-owned `supChoices` through its existing generation-guarded loader (`dashboard-harness-popover.js`, `leadChoices` in `dashboard-lead-permissions.js`), not only Settings `choicesData`. Preserve each picker adapter's data source. Either companion ticket may land first.

Verification boundary:

- Verify a newly discovered composer row is selectable and submits the correct canonical provider/model and effort through the refreshed composer data source, both with and without the shared-picker companion landed.
- Test concurrent discovery within the shared 15-second listing deadline, partial bundled-result retention on HTTP timeout, unrelated harness refresh progress, and absent/empty supported_parameters exclusion only for newly merged Pi entries.

- Go unit tests in `internal/wsagent` covering shared OpenRouter `/api/v1/models` fetch + merge into `PiRPCBackend.Choices` (deduplication preferring bundled metadata, filtering non-tool models, thinking derivation, forced refresh cache clearing, concurrent refresh coalescing, and non-blocking network error/timeout fallback without degrading other harnesses).
- Mandatory manual bundled-host acceptance before Phase 1 completion: select an OpenRouter model ID absent from the bundled get_available_models result but present in the fresh OpenRouter catalog, launch it through the production bundled pi-mux-host.mjs path, and complete a minimal real provider response. Record sanitized model ID, bundle/runtime version, baseline absence, refreshed presence, successful model resolution and completed response, or the exact failure. A mocked catalog/unit test alone does not satisfy this gate; keep automated CI credential-free and free of paid inference by using mocked HTTP fixtures there. The cost-ledger ticket is not a prerequisite for this independent acceptance.
- Frontend/unit/browser verification (`node frontend/build.mjs`, `npm run --prefix frontend verify`, `scripts/generate-package-assets.py`, `internal/frontendcontract`, targeted tests) covering browser `choicesData` 5-minute TTL expiration, composer popover refresh loading/success/error states, and 11-locale parity.

### Result (74959f1099) - 2026-12-18

Pi now probes the bundled SDK and shared OpenRouter catalog concurrently within the listing deadline. Only new catalog entries with explicit `tools` support join the Pi picker. Bundled metadata wins on duplicate IDs, and the per-home SDK cache remains limited to the raw probe. Werk keeps its existing capability policy. Forced refresh expires each shared catalog once, and cancellation of the caller that started a fetch lets live waiters retry without caching that cancellation. The HTTP contracts remain T0.

Settings reloads choices on the next open or load after five minutes. The composer reload control shows progress and errors in all 11 locales, then refreshes its own choices while preserving staged selections and rejecting stale responses.

#### Verification

- Full correctness, fit, test and performance review covered `d9d8682cfa..4211f7c503` and the cancellation repair `4211f7c503..74959f1099`. No Critical or Important findings remain.
- Go vet and focused tests passed. The focused Pi, Support and Werk race run passed 53 tests with zero skips. The wait ratchet, Windows static guards, frontend contracts and unfiltered `wsi18n` tests passed.
- Frontend build, package asset generation and parity checks passed. `npm run --prefix frontend verify` passed 6,849 tests with six unrelated skips. All 13 targeted Node tests and five Chromium tests passed. The refreshed Pi selection submitted the canonical ID and high effort with both the current picker and companion revision `59ef2d1066` in an isolated build. A separate Chromium check confirmed that staged effort survived an incomplete response in both pickers. No verification warnings were emitted.

#### Bundled host acceptance

Owner (5835)=a authorized the two free-model attempts. The production `pi-mux-host.mjs --stdio` bundle used Pi SDK 1.5.2 and Node v25.9.0 (bundle SHA-256 `b368957c5305a0ca7291d30747f48f307c9c961dca8c7107b946160800e57af7`). Both IDs were absent from the 403 bundled OpenRouter entries, appeared after refresh and resolved exactly with `source=catalog`. The merged inventory contained 476 entries on the first check and 478 on the fallback check. OpenRouter listed $0 prompt and completion rates for both.

- `openrouter/recursive/flint-v1.1:free` resolved with a 262,144-token window. The assistant returned `stopReason=error`, category `endpoint`, with zero output tokens. The SDK replaced the initial fetch hook, so the HTTP status was unavailable.
- `openrouter/scaledown/toolcall-fast:free` resolved with a 100,000-token window. One guarded POST returned HTTP 404 with `Provider not allowed by guardrail: 1 endpoint excluded`. The assistant returned zero output tokens. No retry, paid route or guardrail change followed.

Neither model completed a live response. On 2026-12-18 at 09:28 KST, Owner (5850)=a accepted the catalog resolution and real POST evidence for the workspace provider restriction and waived the live completion requirement for this phase.
