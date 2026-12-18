---
title: "Pi SDK OpenRouter 키 우하단·팝오버 슬롯 집계 및 계정 검증 연동"
blocked-by:
  - 261216-feat-pirpc-openrouter-actual-cost-ledger
  - 261216-feat-openrouter-usage-aggregation-and-pricing-catalog
related:
  261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement: pi-sdk-account-slots
  261216-feat-openrouter-usage-aggregation-and-pricing-catalog: overlapping cost forwarding, aggregation, provenance and UI contract; canonical pipeline prerequisite
  261216-feat-pirpc-openrouter-actual-cost-ledger: overlapping additive spend ledger and provenance; canonical pipeline prerequisite
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 99cc052a265d1542
sage-review-completeness-reviewed: 99cc052a265d1542
completed: 2026-12-18
---

# Pi SDK OpenRouter Key Usage, Popover Slot Aggregation, and Account Verification Integration

## Background

The Werkschaft dashboard already implements OpenRouter balance/limit probing (`/api/v1/key` and `/api/v1/credits`), bottom-right compact balance/limit/spend footer rendering (`agents-plugin-tool/internal/wsdashboard/assets/usage.js#L567-L603`), a detailed right-hand API popover panel (daily spend + 56x3h balance burn chart + 7-day model share), and Settings verification badges (`verified`/`rejected`/`unverified`, masked key, recheck). However, that pipeline reads only the dashboard's shared OpenRouter credential store (`ProviderOpenRouter`) and aggregates only Werk provider usage.

Pi SDK (`pi-rpc`) stores per-slot credentials in `auth.json` inside each Pi slot's credential directory (`agents-plugin-tool/internal/wscred/pi_providers.go#L28-L36`) (`default` or named slots). As a result:

1. When an OpenRouter API key is registered in a Pi slot without a matching shared Werk OpenRouter key, the Pi key alone cannot create an OpenRouter balance entry; an entry may still appear from legacy Werk OpenRouter model usage (`agents-plugin-tool/internal/wsdashboard/plan_usage_openrouter.go#L229-L241`).
2. In the usage popover, the left-hand `Pi` slot row displays only a generic "Multi-provider · no plan quota" placeholder, while Pi OpenRouter turns do not populate the right-hand OpenRouter model share; it remains empty when there is no Werk OpenRouter model usage (`agents-plugin-tool/internal/wsdashboard/plan_usage_openrouter.go#L229-L239`). The panel cannot display or switch to distinct Pi-slot OpenRouter keys.
3. In Settings -> Pi Accounts, OpenRouter appears only as a plain `api_key` provider chip with logout — lacking OpenRouter verification status, balance summary, or a recheck trigger.

This ticket integrates Pi SDK slot OpenRouter credentials and Pi OpenRouter usage into the OpenRouter probing, SQLite balance/usage history, `/rail/usage` footer/popover, and Pi Accounts Settings surfaces while preserving T0 compatibility with existing shared-key stores and older binaries.

## Decisions

- **(5456)=a (Full-scope Pi SDK OpenRouter integration):** Treat Pi SDK (`pi-rpc`) slots containing an OpenRouter API key as first-class OpenRouter usage and account identities across all three surfaces: (1) bottom-right footer + usage popover balance/usage charts, (2) Pi Accounts settings cards (OpenRouter verified/rejected/unverified state, balance summary, and manual recheck), and (3) OpenRouter daily spend & 7-day model share aggregation for Pi sessions running OpenRouter models.
  - *Rejected:* `(5456)=b` (footer/popover only without Pi Accounts verification/balance status); `(5456)=c` (auto-sharing one global OpenRouter key across Werk and all Pi slots, rejected so users can keep separate OpenRouter accounts per Pi slot).
- **(5457)=a (Key-scoped popover slots, active-slot compact footer, server-side same-key unification):**
  - **Usage popover right API panel:** Expose OpenRouter entries as key-scoped slots (shared Werk OpenRouter key plus each Pi slot with an OpenRouter key, labeled clearly such as shared/Werk vs `Pi · <slot>`), allowing the user to switch among distinct keys to inspect each key's balance, remaining key limit, daily spend + 56x3h balance burn chart, and 7-day model share.
  - **Same-key automatic unification:** When a Pi slot's OpenRouter API key matches the shared Werk OpenRouter key (determined strictly server-side by cryptographic fingerprint of trimmed key material, never exposing raw secrets to the browser), unify them into a single OpenRouter balance entry so account balance is never duplicated, while folding Pi OpenRouter usage into that unified entry's daily spend bars and 7-day model share (preserving source attribution between Werk and Pi where applicable).
  - **Distinct-key separation:** When a Pi slot holds a distinct OpenRouter key (or when no shared Werk key is configured), probe, persist, and render it as a separate OpenRouter key slot with its own balance/limit telemetry, balance history, daily spend, and 7-day model share.
  - **Bottom-right compact footer:** To keep the footer compact, display only the shared OpenRouter key and the **currently active Pi slot's** OpenRouter key (collapsed to one compact `OR` entry when identical; distinct compact entries with clear slot/source distinction when different).
  - **Usage popover left `Pi` row:** When a Pi slot has an active OpenRouter key, render a concise OpenRouter active/balance summary on the left `Pi` row instead of only the generic no-plan-limit placeholder, linking conceptually to the right-hand API panel.
  - *Rejected:* `(5457)=b` (showing all inactive Pi slots' OpenRouter balances in the compact bottom-right footer); `(5457)=c` (always showing duplicate balance cards when shared Werk and Pi share the exact same API key).
- **(5458)=a (Reuse existing UI patterns, no standalone mockup):** Reuse the existing usage popover slot-list / right OpenRouter panel and Settings OpenRouter verification badge styling directly rather than running a separate `/lead-mockup` pass.
  - *Rejected:* `(5458)=b` (separate interactive mockup pass before ticketing).
- **Compatibility Tier: T0 (transparent, additive storage & JSON fields):**
  - Keep Pi's native per-slot `auth.json` credential format completely unchanged.
  - Keep the existing singleton SQLite table `openrouter_balance_buckets` (`bucket_start` PK) dedicated exclusively to the shared OpenRouter credential so older binaries continue reading and writing it without mixed-account corruption or data loss.
  - Store identity-scoped balance history and attribution as additive T0 extensions of the canonical sibling-owned cost pipeline, with no competing cost ledger and no SQLite schema version bump; older binaries ignore additive tables, and add only optional additive JSON fields to `/rail/usage` and `/api/account/pi/providers` responses while keeping existing fields and shared-entry semantics backward-compatible.

- **(5465)=a (Canonical pipeline ownership and landing order):** `261216-feat-pirpc-openrouter-actual-cost-ledger` owns shared actual-cost ingestion/storage, followed by `261216-feat-openrouter-usage-aggregation-and-pricing-catalog` for shared aggregation; this ticket consumes that pipeline and owns key identity/account integration. Both are hard prerequisites, recorded in blocked-by. Landing order: actual-cost-ledger -> usage-aggregation-and-pricing-catalog -> this ticket.
  - *Rejected:* this ticket owning shared cost plumbing; holding this ticket refinement until sibling contracts are rewritten.
- **(5466)=a (Consumption-time identity and unattributed history):** Record a non-secret key fingerprint on each session/turn at credential consumption time, preserve it across restart/refresh/resume/replay, and never persist raw keys. Preserve legacy/unfingerprinted records separately as unattributed; never fold them into an active rotated key total or drop/reject them for lacking identity.
  - *Rejected:* rejecting or dropping events without fingerprints.
- **(5467)=a (Canonical provenance and capture ownership):** Consume the canonical ledger with provider actual cost, Pi estimate and catalog estimate distinguished; prefer direct measurement and never double-count sources. The one-time empirical capture gate belongs to actual-cost-ledger promotion, not this ticket refinement/promotion; until capture verification, fallback stays limited to pricing-catalog token estimates.
  - *Rejected:* requiring an empirical capture before this ticket promotion; dropping cost attribution from this ticket.

- **(5478) (Confirmed UI acceptance carry-forward):** Preserve the canonical aggregation UI full model table (model, cost, tokens, requests, share; single-model chart filter with repeat-click/clear reset) under selected key identity; explicitly label provider actual cost, Pi estimate and catalog estimate rather than relying on a source/harness indicator. This follows sibling confirmed `(5371)` / `(5372)` and consumer decision `(5465)=a`; do not duplicate the sibling-owned table implementation. Auto-confirmed announced completeness-review fix.
- **(5479) (Pi recheck wire contract):** Add `POST /api/account/pi/openrouter/recheck` with JSON `{ "slot_id": "<existing-slot>" }`, resolving the key strictly server-side and returning only that slot identity plus the same optional verification/balance/checked metadata as its provider summary. Use existing local-viewer, same-origin, no-store account guards and account error conventions. Technical choice: a distinct POST over adding a side-effect parameter to GET providers keeps read/mutation semantics and leaves old GET clients unchanged (T0). Auto-confirmed technical completeness-review fix.
  - *Rejected:* recheck side effects on GET providers.

- **(5480)=a (Visible unattributed legacy costs):** Expose retained unattributed legacy costs in both API and usage popover as a clearly labeled separate summary section (unattributed / legacy records), completely separate from active selectable key balances. Never add these records to an active key balance or total and never infer key ownership from current slot credentials.
  - *Rejected:* (b) database/diagnostic-only retention without popover display.

- **(5498) (Legacy singleton response compatibility):** Keep at most one legacy shared `openrouter` entry; expose distinct key slots in a separate optional collection, never repeated legacy entries. Auto-confirmed announced design-review fix: `plan_usage.go:955-958` emits one legacy entry, `usage-werk.js:58-61` selects the first, and `usage.js:541-598` renders all entries; repeating legacy entries breaks the confirmed T0 contract.
- **(5499) (API-key-only Pi verification):** Gate the new Pi OpenRouter verification, balance and recheck controls on API-key credentials; retain existing OAuth behavior. Auto-confirmed announced design-review fix: confirmed `(5456)` scopes this feature to API keys, while `pi_providers.json:217-225` supports both OAuth and API-key credentials.

## Constraints

- **Required manuals:**
  - `ai-docs/manuals/release-compatibility.md` (T0 storage/wire compatibility verification including old-binary/new-binary/reopen checks; never mix distinct keys into singleton `openrouter_balance_buckets`)
  - `ai-docs/manuals/performance.md` (debounced background probing, bounded in-memory caches, zero hot-path filesystem scan storms under corporate AV)
  - `ai-docs/manuals/testing.md` (unified Go test wait criteria, OS/CI-parity static guards)
  - `ai-docs/manuals/frontend-authoring.md` (frontend scheduling, residency, and fast-verification-first gates)
  - `ai-docs/manuals/config-settings-ui.md` (matches the named `dashboard-settings-account-pirpc.js` and `dashboard-settings-account-runtime.js` assets; no setting-key change is implied)
  - `ai-docs/manuals/dashboard-style.md` (tonal surface tokens, existing OpenRouter card/badge visual language)
  - `ai-docs/manuals/live-ui-workflow.md` (Trap 4: backend Go changes + i18n require Go rebuild and daemon reload; do not rely on pure static live-source swap)
  - `ai-docs/manuals/shipped-surface-boundary.md` (shipped agent text must not depend on repo-only context); locale parity is covered by `ai-docs/manuals/frontend-authoring.md`, with 11 current JSON tables under `agents-plugin-tool/internal/wsi18n/tables/`
- **Security / secret handling:** Never transmit raw OpenRouter API keys to browser endpoints, SSE events, logs, or SQLite. Deduplication and storage identity keys must use a non-reversible server-side fingerprint (e.g., SHA-256 of trimmed API key) or non-secret slot+fingerprint identity.
- **Session vs global active slot accuracy:** Running Pi sessions may remain bound to their launch `AccountSlotID` after the user switches the harness-wide active Pi slot (`PendingAccountSlotID` until compaction or `/clear`). Usage attribution for a Pi session must credit the key fingerprint captured when its credentials were consumed, paired with AccountSlotID; never re-resolve an old turn against the slot current auth.json, while the bottom-right compact footer reflects the harness-wide currently active Pi slot (plus shared Werk key).
- **Distinct keys on the same OpenRouter billing account:** Key-fingerprint deduplication guarantees exact-key identity only; two distinct API keys may still share an upstream OpenRouter `/credits` balance. Keep distinct keys as separate key slots displaying each key's own `/key` limit/spend and returned `/credits` balance without attempting heuristic cross-key merging.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Art

- OpenRouter upstream probes (`/api/v1/key`, `/api/v1/credits`) and 401/403 degradation: search `ProviderOpenRouter` and `openrouter_usage.go` under `agents-plugin-tool/internal/wscred/`.
- Shared OpenRouter plan usage entry, debounce, and balance computation (`totalCredits - totalUsage`): search `plan_usage_openrouter.go` and `plan_usage.go` under `agents-plugin-tool/internal/wsdashboard/`.
- Singleton OpenRouter balance bucket persistence and Werk usage aggregation: search `openrouter_balance_buckets` under `agents-plugin-tool/internal/wsmeta/` (`store.go`, `werk_usage.go`, `snapshot.go`).
- Pi slot registry and per-session `AccountSlotID`; the existing `auth.json` reader returns only provider/type summaries, not API keys (`agents-plugin-tool/internal/wscred/pi_providers.go#L13-L32`): search `AccountSlotView`, `pi_providers.go`, `account_slots.go` under `agents-plugin-tool/internal/wscred/` and `internal/wsagent/`.
- Pi usage cost forwarding (`wslive.UsageCost`) and provider-qualified OpenRouter model IDs (`openrouter/...`): search `pirpc_mapper.go` and `pirpc_oneshot.go` under `agents-plugin-tool/internal/wsagent/`.
- Pi Accounts routes and Settings UI: search `account_pi_native_routes.go`, `account_pi_providers.go`, `dashboard-settings-account-pirpc.js`, and `dashboard-settings-account-runtime.js` under `agents-plugin-tool/internal/wsdashboard/`.
- Bottom-right footer and usage popover OpenRouter rendering: search `drawFooter`, `usage-werk.js`, `usage-popover.js`, `usage-popover-slots.js` (Pi slot rows at lines 442-447 and 729), and `usage.js` under `agents-plugin-tool/internal/wsdashboard/assets/`.

## Prior Decisions

- `261216-feat-openrouter-usage-aggregation-and-pricing-catalog`: confirmed `(5370)` requires combined totals with per-harness attribution; `(5371)` requires OpenRouter-centric copy and a full model table; `(5372)` includes explicitly tagged Pi estimates when direct cost is unavailable; `(5376)` approves token-matrix catalog fallback. The finalized ready contract `(5545)=a` selects a single-model chart filter (repeat click or explicit clear resets), accessible selected state and keyboard activation; table totals/share denominators stay on the unfiltered window. Consume its `(5543)` canonical projections, `(5546)` per-event/subset precedence and `(5550)` Werk adaptation without a second ingestion path.
- `261216-feat-pirpc-openrouter-actual-cost-ledger`: the finalized ready contract satisfies `(4566)=a` with a real SDK OpenRouter capture: provider total is authoritative when totalFromProvider is true; cost components remain informational estimates and must not be summed into that total. `(5542)=a` fixes exact provenance mapping: provider_actual -> Provider actual (제공자 실비용), pi_estimate -> Pi estimate (Pi 추정치), pricing_catalog_estimate -> Pricing-catalog estimate (가격표 추정치). Its fallback rejection is scoped to provider-actual/session-usage display and permits #2 token-matrix catalog estimates. Consume canonical harness_cost_events/seen/daily with `(5540)=a` retention/admission and `(5547)` coverage semantics; `(5548)` / `(5549)` preserve durable token/cost admission, zero-vs-missing and original event time. `(5465)=a` declares both ready siblings hard prerequisites; no capture gate remains pending for this promotion.

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wscred, wsagent, wsmeta, wsdashboard assets and wsi18n paths above |
| scope.surface | cross-module | Credential discovery, session usage, SQLite and dashboard responses |
| scope.new_public_symbol | yes | Recheck wire route is settled in (5479); internal helper names remain implementation details |
| scope.new_type_contract | yes | Optional identity and verification fields on /rail/usage and /api/account/pi/providers |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/plan_usage_pirpc_test.go; agents-plugin-tool/internal/wstestutil/testwait_guard_test.go |
| complexity.reuse_points | confirmed | ProbeOpenRouterUsage; plan_usage_openrouter.go debounce; usage-werk.js; dashboard-settings-account-runtime.js badges |
| complexity.side_effect_risk | high | Probes credentials, persists account history and attributes resumed-session usage |
| risk.correctness | high | Exact-key unification and bound-session attribution must avoid double-counting |
| risk.fit | moderate | Separate slot and API renderers plus overlapping open aggregation and ledger tickets |
| risk.test | high | Multi-slot, rejection, downgrade/reopen and secret-exclusion coverage required |
| risk.security_or_contract | high | Raw credential access and additive cross-version storage and JSON contracts |

## Phases

### Phase 1: Identity-Scoped Pi OpenRouter Probing, Storage, Popover/Footer Slots, and Pi Accounts UI

#### Goals
Wire Pi SDK slot OpenRouter keys and consumption-time identity into the sibling-owned canonical cost pipeline, OpenRouter probing, additive T0 identity/balance persistence, `/rail/usage` footer & popover slot switching, and Pi Accounts Settings UI.

#### Behavioral Contract

1. **Server-Side Pi Slot OpenRouter Credential Discovery & Identity:**
   - Read OpenRouter API keys from each Pi slot's native `auth.json` (`default` and managed slots) strictly server-side without changing `auth.json` format or exposing secret values.
   - Compute a deterministic non-reversible server-side key fingerprint (e.g., SHA-256 of trimmed key) for both the shared Werk OpenRouter key (if configured) and each Pi slot's OpenRouter key.
   - Determine unification strictly by fingerprint equality:
     - Same fingerprint as shared Werk key -> map to the unified shared OpenRouter entry (preserving shared entry identity & legacy table compatibility, while associating the matching Pi slot(s) for attribution and UI cross-reference).
     - Distinct fingerprint -> represent as an independent key-scoped OpenRouter identity linked to the Pi slot(s) holding that fingerprint.

2. **Debounced Probing & Additive T0 Persistence:**
   - Reuse the existing `/api/v1/key` and `/api/v1/credits` probe logic (including 401/403 `/key` rejection vs `/credits` restricted degradation and background debounce) per unique OpenRouter key fingerprint (never double-probing upstream when Werk and a Pi slot share the same key).
   - Keep `openrouter_balance_buckets` exclusively for the shared OpenRouter key. Add identity-scoped SQLite balance buckets and link consumption-time identity to the canonical ledger through additive T0 fields/tables without a schema version bump or a second cost ledger so distinct Pi OpenRouter keys maintain independent 56x3h balance histories, daily spend bars, and 7-day model share without colliding with or corrupting legacy shared data.
   - Consume Pi SDK OpenRouter usage from the canonical sibling-owned ledger/aggregation pipeline (tokens, distinct provider-actual / Pi-estimate / catalog-estimate provenance, model ID, timestamp, AccountSlotID and consumption-time key fingerprint, source pi-rpc) for non-ephemeral turns. Add identity attribution at credential consumption time and preserve it across restart, credential refresh, resume and replay. Keep legacy/unfingerprinted costs separately unattributed; never query the current slot key to assign old costs. Daily spend/model share must retain provenance, prefer direct measurement and avoid double-counting; before empirical verification in the ledger ticket, fallback is limited to pricing-catalog token estimates. Shared ingestion, cost storage and aggregation remain sibling-owned.

3. **API Surfaces (`/rail/usage` & Pi Accounts Routes):**
   - Expose retained unattributed legacy costs in a separate optional summary field/section in `/rail/usage`, clearly labeled and separate from selectable key entries; exclude them from every active-key balance and total.
   - Extend `/rail/usage` additively with key-scoped OpenRouter slot entries (carrying additive metadata such as slot/source identity, display label, active-footer eligibility, unified Pi slot references, and optional source breakdown) while preserving the existing shared `openrouter` singleton entry and shape for backward compatibility. Use a separate optional key-slot collection; never emit multiple legacy `openrouter` entries.
   - Extend `GET /api/account/pi/providers` (and add `POST /api/account/pi/openrouter/recheck` with JSON `slot_id`, as specified in `(5479)`) additively so each slot's `openrouter` provider summary includes optional verification status (`verified`/`rejected`/`unverified`), balance/limit summary, and last-checked metadata, invalidated promptly on Pi login/logout/recheck. New balance/verification metadata and recheck apply only to API-key credentials; reject unsupported OAuth rechecks without mutating credentials, and preserve existing OAuth provider behavior.

4. **Frontend UI (Bottom-Right Footer, Usage Popover, and Settings -> Pi Accounts):**
   - Render the API unattributed / legacy records summary in a separate clearly labeled usage-popover section. It is not a selectable key balance, receives no balance probe, and must never be summed into the active key balance or total.
   - **Bottom-right compact footer (`usage.js`):** Render the shared OpenRouter entry and the currently active Pi slot's OpenRouter entry (collapsed to one `OR` badge when unified by identical key; rendered as distinct compact entries with clear source/slot label when distinct). Switching the active Pi slot refreshes the footer cleanly.
   - **Usage popover right API panel (`usage-werk.js` / `usage-popover.js`):** When multiple distinct OpenRouter keys exist (shared Werk + distinct Pi slot(s)), render a clean slot selector reusing existing popover slot/card styling so the user can switch between keys and inspect each key's balance, key limit remaining, daily spend + 56x3h balance burn chart, and 7-day model share. When unified with shared Werk, display unified balance once while showing combined Werk + Pi OpenRouter daily spend and 7-day model share (with source attribution indicator). Retain the canonical full model table (model, cost, tokens, requests and share with single-model chart filter with repeat-click/clear reset), scoped to the selected key identity; explicitly label provider actual cost, Pi estimate and catalog estimate for table/chart values, preserving sibling-owned implementation. Update right panel header/copy as needed across all 11 locale tables so it reflects API/OpenRouter usage cleanly rather than implying Werk-only when Pi OpenRouter is active.
   - **Usage popover left `Pi` row (`agents-plugin-tool/internal/wsdashboard/assets/usage-popover-slots.js#L442-L447`):** When a Pi slot has an active OpenRouter key, display a compact OpenRouter active/balance summary pill alongside the Pi slot row (and clicking/selecting highlights or selects its corresponding OpenRouter slot in the right panel when applicable) instead of showing only "Multi-provider · no plan quota".
   - **Settings -> Pi Accounts (`dashboard-settings-account-pirpc.js`):** For Pi slots with an OpenRouter API-key credential only (not OAuth), render OpenRouter verification badge (`verified`/`rejected`/`unverified`), concise balance summary (when available), and a manual recheck button reusing the existing Settings OpenRouter badge/control language, without exposing raw key material.

#### Explicitly Deferred Scope
- Finalized sibling contracts in Prior Decisions govern canonical ingestion, retention/admission, per-event provenance and coverage. Key-scoped read projections and unattributed summaries must preserve those semantics rather than invent alternative cost/coverage calculations.
- Shared cost ingestion, cost-ledger storage and shared aggregation implementation belong to the two blocked-by tickets; this ticket consumes and adds identity attribution to their canonical pipeline.
- Real-call empirical capture belongs to the actual-cost-ledger promotion gate. This does not waive dependency closure: both prerequisites must be ready or done before this ticket can move to ready.
- Automatic credential syncing or copying between shared Werk OpenRouter keys and Pi `auth.json` slots (explicitly rejected by `(5456)=a`).
- Heuristic merging of separate OpenRouter API keys belonging to the same upstream billing account.
- Non-OpenRouter Pi API-key provider billing/balance integrations (e.g., Anthropic/OpenAI direct Pi API keys).

#### Verification Expectations
- **Go unit & compatibility tests (run on remote build host / full Go suite):**
  - Credential fingerprint deduplication tests: identical shared + Pi key -> single upstream probe, unified `/rail/usage` entry, Pi usage folded into daily spend & 7-day model share; distinct shared + Pi key -> two independent OpenRouter slots, isolated balance histories, zero cross-key leakage; Pi-only OpenRouter key (no shared key) -> OpenRouter footer + popover entry appears automatically.
  - Multi-slot & bound-session attribution tests: switching global active Pi slot updates compact footer selection while an already-running Pi session retains the fingerprint captured at consumption. Rotate the same slot key before consuming delayed events, restart/refresh/resume/replay, and verify that old turns stay on the original identity; unfingerprinted legacy turns remain separately unattributed and retained.
  - T0 compatibility & downgrade/reopen tests: verify legacy `openrouter_balance_buckets` writes/reads remain untouched for shared key, new identity-scoped SQLite tables coexist cleanly under schema version 1, old-binary read/write simulation does not lose or corrupt shared or Pi-slot history, and `/rail/usage` + `/api/account/pi/providers` remain additive. Assert the legacy OpenRouter singleton stays singular with multiple Pi keys and old clients ignore the optional key-slot collection.
  - Security test: assert raw OpenRouter API key strings never appear in `/rail/usage`, `/api/account/pi/providers`, `/api/account/pi/openrouter/recheck` request-derived errors/responses, SQLite columns, or error logs.
  - Unified wait criteria & static guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`), plus all-11-locale i18n parity tests (`internal/wsi18n`).
  - Canonical integration tests: consume sibling cost records without a competing ledger; preserve provider-actual / Pi-estimate / catalog-estimate provenance, direct-first resolution and no double-counting; verify pre-capture fallback restrictions using fixtures without making this ticket own the real-call capture.
  - Recheck backend tests: slot-isolated successful/rejected/restricted/missing-key rechecks; invalid or absent slot input follows existing slot validation; local-viewer/same-origin/method guards; OAuth credentials exclude new controls and cannot invoke API-key recheck while existing OAuth behavior remains unchanged; login/logout/recheck promptly invalidate cached verification and balance without leaking stale prior-key state or raw keys. Verify old GET providers behavior and additive optional metadata are unchanged.
  - Unattributed visibility tests: retain and expose legacy/unfingerprinted costs in the separate API summary and popover section; verify they cannot select a key, trigger a balance probe or affect any active-key balance/total, including after key rotation. Check clear localized labels across all locale tables.
- **Frontend fast verification gates:**
  - `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, asset sync/generation checks, `internal/frontendcontract`, and targeted unit/render tests covering single unified key, distinct shared+Pi keys, Pi-only key, active Pi slot switching, Pi Accounts OpenRouter badge/recheck state, selected-key full model table/filtering, and explicit provider-actual/Pi-estimate/pricing-catalog-estimate labels with all-locale parity. Verify exact sibling provenance mapping, mixed-event precedence including explicit zero, no component surcharge, canonical retention/admission and coverage, and the inherited single-model filter reset/keyboard behavior with unfiltered table totals/share denominators.

- **UI reuse capture comparison (5458=a):** Capture the implementation footer, popover slot list/right API chart panel, and Pi Accounts verification/recheck states side-by-side with existing references: `agents-plugin-tool/internal/wsdashboard/assets/usage.js#L567-L603`, `agents-plugin-tool/internal/wsdashboard/assets/usage-werk.js#L458-L463`, `agents-plugin-tool/internal/wsdashboard/assets/usage-popover-slots.js#L442-L447`, and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-runtime.js#L430-L455`. Record capture artifact paths and comparison in Result for unified, distinct-key, Pi-only, active-slot-switch, and rejected/restricted states. This verifies approved UI reuse without a standalone mockup.

### Result (f806d18ca6) - 2026-12-18

The first review candidate was `f806d18ca6`. Repairs through `fcf0aaec61` completed this phase.

- Pi SDK and Werk attach a server-side SHA-256 fingerprint of the trimmed literal key at consumption. The canonical ledger keeps replay identity independent of the key. Historical costs without a trusted fingerprint stay in a separate read-only summary after rotation. OAuth, environment-only credentials and caller overrides do not establish a Pi slot identity.
- Exact matches share a probe and one balance. Distinct keys keep separate histories even if the upstream balances agree. The popover scopes the existing charts, model filter, provenance and totals to the selected key. The compact footer follows the active Pi slot and shared key. All 11 locales include the new labels.
- Pi Accounts verifies API keys through the guarded slot-only POST. Verification refreshes the view without evicting warm workers. During discovery or probing, `openRouterPending` allows a visible page to reuse one batch of ordinary reads at 2, 11 and 32 seconds, even with the popover closed. Account changes retire stale callbacks. Hidden pages suspend reads.

#### T0 compatibility

Paths below are relative to `agents-plugin-tool/internal/`. Pi's native credential format and SQLite schema version 1 remain unchanged.

- At `f30adeeaa5`, `wsmeta/werk_usage.go:395–410` and `snapshot.go:510` write and read only the shared balance table. At `fcf0aaec61`, `wsmeta/openrouter_identity.go:64–79` writes keyed buckets separately and `snapshot.go:515–525` loads both. The old writer groups carry rows by event kind (`harness_cost_write.go:75–85`), preserving the opaque identity mapped through the additive table at `store.go:724`. Simulated old writes and reopen retained keyed history and left old untagged events unattributed (`openrouter_identity_test.go:357–467,471–623`).
- Old clients consume the singleton entries array and ordinary provider fields (`wsdashboard/assets/usage-popover.js:409` and `dashboard-settings-account-pirpc.js:293–310` at base). The new daemon adds optional fields (`wsdashboard/plan_usage.go:1233–1247`, `wscred/pi_providers.go:30–32`). The new UI accepts earlier responses and gates recheck on the API-key summary (`usage-token-matrix.js:72–77`, `dashboard-settings-account-pirpc.js:368–369`).

#### Verification

All checks used local mocks or offline fixtures on the Home Mac. No live provider calls, daemon reload or live-source swap ran.

- Node and Electron 45.3.2 passed the Pi SDK verifier. Full race tests passed in wscred, wsmeta, werk and wspiruntime, and short race tests passed in wsagent. The remaining short Go sweep passed 93 packages with six containing no tests. The final shuffled race selection `OpenRouter|PiNative|PiSlotProvider|PlanUsagePi|AccountPi` passed across wsdashboard, wscred and werk, covering delayed discovery, rechecks, attribution, isolation and secret exclusion. Vet, frontend contracts, locale parity, harness-name guard, Go and JS wait ratchets, Windows static guards and `git diff --check` passed.
- The dashboard short race suite exposed an ordering issue fixed in `f806d18ca6`. Three independent failures reproduced against base with an overlay of the original files. `TestBoardJSONGoldenParity` and `TestBoardKeepWiring` had stale expectations. `TestTransientReadIndexRetainsAndRetriesEndedSession` reproduced a race in `transient_read_test.go:22,48` and `index.go:1026`. Both the dashboard run and the base transient reproduction emitted two race warnings each. The passing checks emitted zero warnings.
- `node frontend/build.mjs --install`, `npm run --prefix frontend verify` (6,951 passed, six unrelated skips), asset generation and `generate-package-assets.py --check` passed. Focused VM tests passed 24/24, including a settled Pi-only balance on the second follow-up at startup and after login. The wider VM set passed 77/79 with only the two baseline CSS assertions below.
- Compared `/private/tmp/pi-qa.C6TQIbcA/run-6Qm1of/{unified,distinct,pi-only,active-switch,rejected,restricted,unverified}.png` against the four existing UI references in (5458) at `f30adeeaa5`. All seven side-by-side views matched the intended reuse of footer, popover and account controls. Offline Chromium passed 122 checks with zero warnings, errors or network requests.

#### Review

- Full R1 over `f30adeeaa5..f806d18ca6` requested repairs. Findings are at `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@b9c21fc5/review-paths/bc30e218-01-findings.md`.
- Targeted full R2 over `f806d18ca6..fcf0aaec61` cleared all four lenses with zero open Critical or Important findings. Findings are at `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@b9c21fc5/review-paths/b466c967-01-findings.md`. R2 closed PIOR-R1-I1 (worker eviction), PIOR-R1-I2 (delayed footer), PIOR-R1-M1 (published balance assertions), PIOR-R1-M2 (bounded waits and cleanup) and PIOR-R1-M3 (one auth document read per snapshot).
- The lead deferred PIOR-R1-M4 (balance helper reuse), PIOR-R1-M5 (normalizer ownership), PIOR-R1-M6 (probe handoff duplication), PIOR-R1-M7 (incremental retention pruning), PIOR-R1-B1 (existing `:has()` assertions in `usage.test.js:437` and `usage-slots.test.js:565`, independently reproduced at base) and PIOR-R2-M1 (failure diagnostics for synthetic payloads in `openrouter_probe_test.go:1123–1129,1181–1191`, no production exposure).
