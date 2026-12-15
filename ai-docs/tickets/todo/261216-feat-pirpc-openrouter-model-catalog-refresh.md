---
title: pi-rpc·OpenRouter 모델 카탈로그 갱신 및 컴포저 새로고침
related:
  261216-feat-unified-model-selector-and-overlay-expansion: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
  261216-feat-pirpc-openrouter-actual-cost-ledger: companion dogfood ticket from the same pi-rpc/OpenRouter UX thread
---

# Refresh Pi-RPC and OpenRouter Model Catalogs and Expose Composer Reload

## Background

During dogfooding of `pi-rpc` with OpenRouter (2026-12-16), a brand-new OpenRouter model released the same day was missing from the model dropdown, even though typing the model string directly worked (direct input bypasses the advertised catalog and passes through `--provider` / `--model`).

Verified codebase and local managed `pi` v1.5.2 evidence:

- `PiRPCBackend.Choices` (`agents-plugin-tool/internal/wsagent/pirpc.go:319-384`) probes `pi --mode rpc --no-session -ne -ns -np --no-themes -na -nc -nbt` using `get_available_models` (10s timeout) behind a 5-minute per-Pi-home memory cache (`pirpc.go:258`) and Support's 5-minute choices cache (`support.go:42-43`, 30s on failure). Backend expiry is lazy on request with no periodic background refresh.
- Browser combobox `choicesData` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-combobox.js:36`) has no time-based TTL and stays cached indefinitely until manual reload or `ws-account-changed`.
- Settings Tier Routing (`dashboard-settings-tiers.js:321`) and Capability Tier Matrix (`dashboard-settings-tier-matrix.js:263`) already expose a "Reload Models" button wired to `POST /support/choices/refresh` (`support.go:1033`, `support_refresh.go:49`), whereas the composer "Model & Effort" popover has no refresh button.
- Inspecting the pinned managed `pi` v1.5.2 runtime (`agents-plugin-tool/internal/wspiruntime/manifest.go:9-11`) showed that `pi` persists live catalogs in `~/.pi/agent/models-store.json` (`FileModelsStore`) and provides a dedicated CLI subcommand `pi update --models` to refresh model catalogs only, while RPC mode exposes no refresh command around `get_available_models`. Currently `POST /support/choices/refresh` clears only Werkschaft's Go and browser caches and re-probes `get_available_models` without running `pi update --models`, so stale `models-store.json` entries are never updated.
- Separately, the `werk` harness already implements direct HTTP discovery against OpenRouter `/api/v1/models` (`agents-plugin-tool/internal/wsagent/werk_models.go:31,203,271`).

## Decisions

- **(4565)=a (Owner confirmed 2026-12-16):**
  1. When `POST /support/choices/refresh` targets `pi-rpc` (or all harnesses), run `pi update --models` under the resolved `PI_CODING_AGENT_DIR` / Pi home before re-probing `get_available_models`, so `~/.pi/agent/models-store.json` actually refreshes with newly released OpenRouter and provider models. During Office refinement, also evaluate supplementing `pi-rpc` choices with direct OpenRouter `/api/v1/models` discovery when an OpenRouter key is configured.
  2. Add a manual model-refresh control inside the composer "Model & Effort" popover calling `/support/choices/refresh` with loading/error feedback, alongside existing Settings reload buttons.
  3. Add time-based TTL expiry / invalidation to the browser `choicesData` cache so long-lived dashboard tabs do not serve stale catalogs indefinitely.
  - *Rejected:* Adding only a composer refresh button and browser cache TTL without invoking `pi update --models` (leaves stale `~/.pi/agent/models-store.json` catalogs unchanged unless the user runs `pi update --models` manually outside Werkschaft).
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
- `pi update --models` execution must use a bounded timeout, coalesce concurrent refreshes (`support_listing.go:82` pattern), avoid blocking other harnesses when `pi` or network refresh fails, and fall back cleanly to existing cached models when offline (`--offline` / `PI_OFFLINE=1` or network error).
- Preserve Go 1.23.0 module compatibility and `rule.unified-test-wait-criteria` (unified wait helpers, OS/CI static guards, no raw sleeps or per-test JS timeouts).
- Pre-`ready/` refinement in the Office session: settle `pi update --models` timeout and failure surfacing, exact browser cache TTL duration, whether direct OpenRouter `/api/v1/models` merging is also needed for `pi-rpc` (verifying `pi` execution compatibility for entries outside `models-store.json`), and composer refresh control placement/i18n.

## Phases

### Phase 1: Wire `pi update --models` into refresh, add browser cache TTL, and add composer refresh trigger

Extend the `pi-rpc` refresh path so `POST /support/choices/refresh` updates Pi's model catalog via `pi update --models` before re-probing `get_available_models`, add bounded TTL invalidation to the browser choices cache, and expose a manual refresh control in the composer model popover.

Verification boundary:

- Go unit and integration tests covering `pi update --models` invocation, resolved `PI_CODING_AGENT_DIR` propagation, concurrent refresh coalescing, and timeout/offline fallback without degrading other harnesses.
- Frontend/browser tests verifying browser `choicesData` TTL expiration and composer popover refresh button loading, success, and error states.
