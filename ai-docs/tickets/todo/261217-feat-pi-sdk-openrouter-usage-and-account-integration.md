---
title: "Pi SDK OpenRouter 키 우하단·팝오버 슬롯 집계 및 계정 검증 연동"
related:
  261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement: pi-sdk-account-slots
---

# Pi SDK OpenRouter Key Usage, Popover Slot Aggregation, and Account Verification Integration

## Background

The Werkschaft dashboard already implements OpenRouter balance/limit probing (`/api/v1/key` and `/api/v1/credits`), bottom-right compact footer rendering (`OR $XX.XX`), a detailed right-hand API popover panel (daily spend + 56x3h balance burn chart + 7-day model share), and Settings verification badges (`verified`/`rejected`/`unverified`, masked key, recheck). However, that pipeline reads only the dashboard's shared OpenRouter credential store (`ProviderOpenRouter`) and aggregates only Werk provider usage.

Pi SDK (`pi-rpc`) stores per-slot credentials inside each Pi slot's `auth.json` directory (`default` or named slots). As a result:

1. When an OpenRouter API key is registered in a Pi slot without a matching shared Werk OpenRouter key, the bottom-right OpenRouter indicator never appears.
2. In the usage popover, the left-hand `Pi` slot row displays only a generic "multi-provider / no plan limit" placeholder, while the right-hand OpenRouter panel shows empty 7-day model share ("no usage recorded in the last 7 days") even after active Pi OpenRouter sessions run, and cannot display or switch to distinct Pi-slot OpenRouter keys.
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
  - Store per-identity (key/slot-scoped) OpenRouter balance history and Pi OpenRouter usage attribution in new additive SQLite tables (schema version 1) ignored by older binaries, and add only optional additive JSON fields to `/rail/usage` and `/api/account/pi/providers` responses while keeping existing fields and shared-entry semantics backward-compatible.

## Constraints

- **Required manuals:**
  - `ai-docs/manuals/release-compatibility.md` (T0 storage/wire compatibility verification including old-binary/new-binary/reopen checks; never mix distinct keys into singleton `openrouter_balance_buckets`)
  - `ai-docs/manuals/performance.md` (debounced background probing, bounded in-memory caches, zero hot-path filesystem scan storms under corporate AV)
  - `ai-docs/manuals/testing.md` (unified Go test wait criteria, OS/CI-parity static guards)
  - `ai-docs/manuals/frontend-authoring.md` (frontend scheduling, residency, and fast-verification-first gates)
  - `ai-docs/manuals/dashboard-style.md` (tonal surface tokens, existing OpenRouter card/badge visual language)
  - `ai-docs/manuals/live-ui-workflow.md` (Trap 4: backend Go changes + i18n require Go rebuild and daemon reload; do not rely on pure static live-source swap)
  - `ai-docs/manuals/shipped-surface-boundary.md` (all user-facing strings downstream-first; update all 11 locale tables under `internal/wsi18n/tables/` for any new keys)
- **Security / secret handling:** Never transmit raw OpenRouter API keys to browser endpoints, SSE events, logs, or SQLite. Deduplication and storage identity keys must use a non-reversible server-side fingerprint (e.g., SHA-256 of trimmed API key) or non-secret slot+fingerprint identity.
- **Session vs global active slot accuracy:** Running Pi sessions may remain bound to their launch `AccountSlotID` after the user switches the harness-wide active Pi slot (`PendingAccountSlotID` until compaction or `/clear`). Usage attribution for a Pi session must credit the OpenRouter key identity actually bound to that session (`AccountSlotID`), while the bottom-right compact footer reflects the harness-wide currently active Pi slot (plus shared Werk key).
- **Distinct keys on the same OpenRouter billing account:** Key-fingerprint deduplication guarantees exact-key identity only; two distinct API keys may still share an upstream OpenRouter `/credits` balance. Keep distinct keys as separate key slots displaying each key's own `/key` limit/spend and returned `/credits` balance without attempting heuristic cross-key merging.

## Prior Art

- OpenRouter upstream probes (`/api/v1/key`, `/api/v1/credits`) and 401/403 degradation: search `ProviderOpenRouter` and `openrouter_usage.go` under `agents-plugin-tool/internal/wscred/`.
- Shared OpenRouter plan usage entry, debounce, and balance computation (`totalCredits - totalUsage`): search `plan_usage_openrouter.go` and `plan_usage.go` under `agents-plugin-tool/internal/wsdashboard/`.
- Singleton OpenRouter balance bucket persistence and Werk usage aggregation: search `openrouter_balance_buckets` under `agents-plugin-tool/internal/wsmeta/` (`store.go`, `werk_usage.go`, `snapshot.go`).
- Pi slot registry, `auth.json` credential reader, and per-session `AccountSlotID`: search `AccountSlotView`, `pi_providers.go`, `account_slots.go` under `agents-plugin-tool/internal/wscred/` and `internal/wsagent/`.
- Pi usage cost forwarding (`wslive.UsageCost`) and provider-qualified OpenRouter model IDs (`openrouter/...`): search `pirpc_mapper.go` and `pirpc_oneshot.go` under `agents-plugin-tool/internal/wsagent/`.
- Pi Accounts routes and Settings UI: search `account_pi_native_routes.go`, `account_pi_providers.go`, `dashboard-settings-account-pirpc.js`, and `dashboard-settings-account-runtime.js` under `agents-plugin-tool/internal/wsdashboard/`.
- Bottom-right footer and usage popover OpenRouter rendering: search `drawFooter`, `usage-werk.js`, `usage-popover.js`, and `usage.js` under `agents-plugin-tool/internal/wsdashboard/assets/`.

## Phases

### Phase 1: Identity-Scoped Pi OpenRouter Probing, Storage, Popover/Footer Slots, and Pi Accounts UI

#### Goals
Wire Pi SDK slot OpenRouter keys and Pi OpenRouter session usage end-to-end into OpenRouter probing, additive T0 persistence, `/rail/usage` footer & popover slot switching, and Pi Accounts Settings UI.

#### Behavioral Contract

1. **Server-Side Pi Slot OpenRouter Credential Discovery & Identity:**
   - Read OpenRouter API keys from each Pi slot's native `auth.json` (`default` and managed slots) strictly server-side without changing `auth.json` format or exposing secret values.
   - Compute a deterministic non-reversible server-side key fingerprint (e.g., SHA-256 of trimmed key) for both the shared Werk OpenRouter key (if configured) and each Pi slot's OpenRouter key.
   - Determine unification strictly by fingerprint equality:
     - Same fingerprint as shared Werk key -> map to the unified shared OpenRouter entry (preserving shared entry identity & legacy table compatibility, while associating the matching Pi slot(s) for attribution and UI cross-reference).
     - Distinct fingerprint -> represent as an independent key-scoped OpenRouter identity linked to the Pi slot(s) holding that fingerprint.

2. **Debounced Probing & Additive T0 Persistence:**
   - Reuse the existing `/api/v1/key` and `/api/v1/credits` probe logic (including 401/403 `/key` rejection vs `/credits` restricted degradation and background debounce) per unique OpenRouter key fingerprint (never double-probing upstream when Werk and a Pi slot share the same key).
   - Keep `openrouter_balance_buckets` exclusively for the shared OpenRouter key. Add identity-scoped SQLite balance-bucket and Pi OpenRouter usage-attribution tables (schema version 1, additive T0) so distinct Pi OpenRouter keys maintain independent 56x3h balance histories, daily spend bars, and 7-day model share without colliding with or corrupting legacy shared data.
   - Record Pi SDK OpenRouter usage (tokens, provider-reported or catalog-estimated cost, model ID, timestamp, bound `AccountSlotID` / resolved key fingerprint, source `pi-rpc`) on non-ephemeral Pi OpenRouter turns so daily spend bars and 7-day model share populate accurately for both unified and distinct Pi OpenRouter keys.

3. **API Surfaces (`/rail/usage` & Pi Accounts Routes):**
   - Extend `/rail/usage` additively with key-scoped OpenRouter slot entries (carrying additive metadata such as slot/source identity, display label, active-footer eligibility, unified Pi slot references, and optional source breakdown) while preserving the existing shared `openrouter` entry shape for backward compatibility.
   - Extend `GET /api/account/pi/providers` (and add a targeted recheck endpoint or parameter scoped by `slot_id` for OpenRouter) additively so each slot's `openrouter` provider summary includes optional verification status (`verified`/`rejected`/`unverified`), balance/limit summary, and last-checked metadata, invalidated promptly on Pi login/logout/recheck.

4. **Frontend UI (Bottom-Right Footer, Usage Popover, and Settings -> Pi Accounts):**
   - **Bottom-right compact footer (`usage.js`):** Render the shared OpenRouter entry and the currently active Pi slot's OpenRouter entry (collapsed to one `OR` badge when unified by identical key; rendered as distinct compact entries with clear source/slot label when distinct). Switching the active Pi slot refreshes the footer cleanly.
   - **Usage popover right API panel (`usage-werk.js` / `usage-popover.js`):** When multiple distinct OpenRouter keys exist (shared Werk + distinct Pi slot(s)), render a clean slot selector reusing existing popover slot/card styling so the user can switch between keys and inspect each key's balance, key limit remaining, daily spend + 56x3h balance burn chart, and 7-day model share. When unified with shared Werk, display unified balance once while showing combined Werk + Pi OpenRouter daily spend and 7-day model share (with source attribution indicator). Update right panel header/copy as needed across all 11 locale tables so it reflects API/OpenRouter usage cleanly rather than implying Werk-only when Pi OpenRouter is active.
   - **Usage popover left `Pi` row:** When a Pi slot has an active OpenRouter key, display a compact OpenRouter active/balance summary pill alongside the Pi slot row (and clicking/selecting highlights or selects its corresponding OpenRouter slot in the right panel when applicable) instead of showing only "multi-provider / no plan limit".
   - **Settings -> Pi Accounts (`dashboard-settings-account-pirpc.js`):** For any Pi slot whose `pi_providers` includes `openrouter`, render OpenRouter verification badge (`verified`/`rejected`/`unverified`), concise balance summary (when available), and a manual recheck button reusing the existing Settings OpenRouter badge/control language, without exposing raw key material.

#### Explicitly Deferred Scope
- Automatic credential syncing or copying between shared Werk OpenRouter keys and Pi `auth.json` slots (explicitly rejected by `(5456)=a`).
- Heuristic merging of separate OpenRouter API keys belonging to the same upstream billing account.
- Non-OpenRouter Pi API-key provider billing/balance integrations (e.g., Anthropic/OpenAI direct Pi API keys).

#### Verification Expectations
- **Go unit & compatibility tests (run on remote build host / full Go suite):**
  - Credential fingerprint deduplication tests: identical shared + Pi key -> single upstream probe, unified `/rail/usage` entry, Pi usage folded into daily spend & 7-day model share; distinct shared + Pi key -> two independent OpenRouter slots, isolated balance histories, zero cross-key leakage; Pi-only OpenRouter key (no shared key) -> OpenRouter footer + popover entry appears automatically.
  - Multi-slot & bound-session attribution tests: switching global active Pi slot updates compact footer selection while an already-running Pi session attributes its OpenRouter usage to its bound `AccountSlotID`'s key fingerprint.
  - T0 compatibility & downgrade/reopen tests: verify legacy `openrouter_balance_buckets` writes/reads remain untouched for shared key, new identity-scoped SQLite tables coexist cleanly under schema version 1, old-binary read/write simulation does not lose or corrupt shared or Pi-slot history, and `/rail/usage` + `/api/account/pi/providers` remain additive.
  - Security test: assert raw OpenRouter API key strings never appear in `/rail/usage`, `/api/account/pi/providers`, SQLite columns, or error logs.
  - Unified wait criteria & static guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`), plus all-11-locale i18n parity tests (`internal/wsi18n`).
- **Frontend fast verification gates:**
  - `node frontend/build.mjs --install`, `npm run --prefix frontend verify`, asset sync/generation checks, `internal/frontendcontract`, and targeted unit/render tests covering single unified key, distinct shared+Pi keys, Pi-only key, active Pi slot switching, and Pi Accounts OpenRouter badge/recheck state.
