---
title: "플랜 사용량 resets 모달에 Codex 리셋 크레딧 조회 및 홀딩 리셋 연동"
sage-review-design: skipped
sage-review-completeness: completed
sage-review-completeness-reviewed: 353d1de9b318f400
---

# 플랜 사용량 resets 모달에 Codex 리셋 크레딧 조회 및 홀딩 리셋 연동

## Background

Externally sourced, not verified against this repository: OpenAI Codex exposes banked usage-limit reset credits (internally named `rate-limit-reset-credits`, surfaced in `codex-cli 0.170.0` TUI `/usage` as "Usage limit resets" / "Redeem reset" and in `codex app-server --experimental` as `account/rateLimits/read` → `rateLimitResetCredits` and `account/rateLimitResetCredit/consume`):

- `GET https://chatgpt.com/backend-api/wham/rate-limit-reset-credits` (authenticated with the same Codex OAuth `Authorization: Bearer <token>`, optional `ChatGPT-Account-Id`, and `originator: codex_cli_rs` already used by `agents-plugin-tool/internal/wsdashboard/plan_usage_probe.go:221-251`)
- `POST https://chatgpt.com/backend-api/wham/rate-limit-reset-credits/consume` (payload `{credit_id, redeem_request_id}`)

Currently, Werkschaft only queries `/backend-api/wham/usage` for 5-hour and 7-day rolling windows (`agents-plugin-tool/internal/wscred/openai_usage.go:21`, `agents-plugin-tool/internal/wsdashboard/plan_usage.go:470`), and the Plan Usage dialog (`.usage-pop`, `agents-plugin-tool/internal/wsdashboard/assets/usage-popover.js:447`, `usage-popover-slots.js:194-249, 429-449`) renders only a static `span.up-nc-r` reset-time label with a tooltip (`usage-popover.js:95-97`).

Owner `(2614)=b` and `(2615)=a` approved adding both read and hold-to-confirm redeem support for Codex reset credits inside the Plan Usage dialog's resets modal across **all Codex account slots** (including inactive slots without switching the active slot), reusing existing `.usage-pop` styling and shared `WsHoldConfirm` (1500 ms) without a separate mockup stage.

## Decisions

- **Compatibility Tier — T0 (transparent):** Additive transient JSON fields and new dashboard HTTP routes (`/rail/usage/codex-resets`, `/rail/usage/codex-resets/consume`). Keep credit snapshots in RAM keyed by slot/account identity rather than extending persisted structs in `plan-usage.json` (`plan_usage.go:628` legacy fixed-struct serializer), so older binaries ignore unknown transient fields and cannot lose stored data.
- **All Codex slots supported (`(2615)=a`):** Both read and consume take an explicit `slot_id`, resolve that slot's `ConfigDir` via `ResolveHarnessHome` without switching the active slot, and revalidate slot/account identity before redemption.
- **`(2616)` Explicit non-empty `slot_id` on both routes; single-slot rows send `wscred.DefaultAccountSlotID` (`"default"`):** `wscred.ResolveHarnessHomeFromRegistry` (`agents-plugin-tool/internal/wscred/account_slots.go:262-269`) maps an empty slot ID to the registry's *current active* slot and `DefaultAccountSlotID` to the implicit default home, so an empty-`slot_id` fallback could redeem against whichever slot became active between read and consume. Both routes reject an empty `slot_id` with 400. Multi-slot `.up-acct-row` rows send their `data-slot-id`; the single-account `.up-hr[data-k="codex"]` row (rendered when `slotsOf("codex")` has at most one entry, `usage-popover-slots.js` `drawGroup1`) sends that sole slot's `id`, or `"default"` when the list is empty (switcher off / no registry). Rejected: implicit default-home fallback on empty `slot_id` - it resolves to the moving active slot and breaks the identity revalidation the consume guard relies on.
- **Strict mutation guard for consume:** Reuse the account-mutation posture in `agents-plugin-tool/internal/wsdashboard/account_routes.go:87-109` and `inbox_routes.go:201` (`sameOrigin`): local viewer only, exact `POST` method, reject cross-site `Sec-Fetch-Site`, reject missing/null/duplicate `Origin`, require explicit `slot_id` and `credit_id`, generate/propagate idempotent `redeem_request_id` UUID, and enforce per-`(slot_id, credit_id)` server-side duplicate-submit locking.
- **Reuse shared `WsHoldConfirm` (1500 ms):** Use `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js` (1500 ms default) for the Redeem action inside the resets modal, keeping it distinct from the 750 ms account-switch hold in `usage-popover-slots.js:1-2` and avoiding stacked confirmation dialogs.
- **Bypass 5-second usage debounce after consume:** Calling existing `refresh(true)` immediately after redemption can hit the 5-second forced debounce (`plan_usage_probe.go:62, 128`) and return stale pre-reset percentages. Post-consume refresh must invalidate the slot's cached reset credits and force-reprobe usage for that slot bypassing the 5-second debounce.
- **Forward-tolerant upstream parsing:** Support observed `codex-cli 0.170.0` fields (`available_count`, `credits[]`: `credit_id`, `status` [`available`/`redeeming`/`redeemed`/`expired`], `title`, `description`, `reset_type`, `granted_at`, `expires_at`, `windows_reset`; consume outcomes `redeemed`, `nothingToReset`/`nothing_to_reset`, `noCredit`/`no_credit`, `alreadyRedeemed`/`already_redeemed`, `notReady`/`not_ready`, `notFound`/`not_found`, `canceled`) while ignoring unknown fields and degrading gracefully when tokens are expired, API-key mode is active, or the endpoint returns non-200. (Externally sourced wire claims; `git grep -n 'rate-limit-reset-credits' HEAD -- agents-plugin-tool` returned no matches.)

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Follow matching `AGENTS.md` Implementation Conventions before editing:
  - `ai-docs/manuals/shipped-surface-boundary.md` (no repo-only assumptions)
  - `ai-docs/manuals/release-compatibility.md` (maintain T0 transparency; no `plan-usage.json` persisted schema changes)
  - `ai-docs/manuals/performance.md` (never block `/rail/usage` latency on synchronous reset-credit network calls; RAM-only credit cache; bounded HTTP timeouts)
  - `ai-docs/manuals/testing.md` (event-driven browser synchronization, deterministic cancellation checks, no fixed sleeps)
  - `ai-docs/manuals/dashboard-style.md` (borderless Material tonal surface system, canonical CSS tokens, accessible dialog semantics)
- Never expose raw OAuth access tokens or raw `ChatGPT-Account-Id` values in HTTP responses, DOM attributes, or logs.
- Never trigger OAuth login/refresh flows or switch the active account slot when querying or redeeming an inactive slot.
- Translate every new i18n key across all 11 locale tables (`agents-plugin-tool/internal/wsi18n/tables/*.json`) and keep `go test -race ./internal/wsi18n/...` green.
- Keep `TestCSSClassesDoNotCollideAcrossModules` green.

## Prior Art

- Codex OAuth `auth.json` credential loading and headers: `agents-plugin-tool/internal/wsdashboard/plan_usage_probe.go:221-251`.
- Slot home resolution & cache lifecycle: `agents-plugin-tool/internal/wsdashboard/plan_usage.go:329-400, 749, 1107-1142`.
- Account mutation HTTP guard (`sameOrigin`, local viewer, cross-site check): `agents-plugin-tool/internal/wsdashboard/account_routes.go:87-109` and `inbox_routes.go:201`.
- Plan Usage dialog & Codex single/multi-slot rows: `agents-plugin-tool/internal/wsdashboard/assets/usage-popover.js:69-99, 299-335, 447-570`, `usage-popover-slots.js:194-249, 429-449`, `usage.css:258-288`.
- Shared hold-to-confirm controller: `agents-plugin-tool/internal/wsdashboard/assets/hold-confirm.js:2, 215-297`.

## Prior Decisions

- 76b91bcfe (2026-12-04, commit): "Cached inactive cells use class up-nc-cached (live cells keep up-nc-live); unprobed fallback is div.up-acct-nocache with js.usage.preview_no_cache." — bearing: constrains
- cfc6ca35b (2026-12-04, commit): "Dim all live rows during previews and retire hidden preview cells rather than retaining obsolete pill-based cell swapping." — bearing: constrains
- fea4b4164 (2026-11-24, commit): "Decision 7 retains Codex auth.json as the only credential source for Codex plan usage. The existing history reader still accepts samples recorded via Pi." — bearing: constrains
- 4c50ad056 (2026-11-16, commit): "Known decoded exp only refuses expired tokens, never establishes authenticity; unknown expiry remains upstream-authoritative. Invalid JSON/access/header values fail before transport." — bearing: constrains
- f9b3c7924 (2026-11-13, commit): "Viewer requests drive shared queries, avoiding a resident app-server or polling without viewers. Separate usage assets keep shared rail hooks minimal." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/plan_usage_codex_resets.go (new), daemon_http.go, plan_usage.go, assets/usage-popover.js, assets/usage-popover-slots.js, assets/usage.css, internal/wsi18n/tables/*.json |
| scope.surface | cross-module | Dashboard HTTP routes connect Go handlers, browser UI, and wsi18n tables |
| scope.new_public_symbol | unknown | New HTTP endpoints are specified; exported Go symbol names are not specified |
| scope.new_type_contract | yes | New /rail/usage/codex-resets and /rail/usage/codex-resets/consume request/response contracts |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/css_collision_test.go#L276; existing plan_usage_slots_test.go and testdata/usage-popover.browser.cjs; new test filenames are unspecified |
| complexity.reuse_points | confirmed | Read queryCodex at agents-plugin-tool/internal/wsdashboard/plan_usage_probe.go#L221-L251, account guard at account_routes.go#L87-L109, and assets/hold-confirm.js#L215-L297 |
| complexity.side_effect_risk | high | Consume redeems account credits upstream; slot identity and duplicate-submit locking govern irreversible requests |
| risk.correctness | high | Inactive-slot isolation, concurrent redemption, and bypass of usage debounce must avoid stale or misattributed results |
| risk.fit | moderate | New modal must coexist with account-row hold switching and popover redraw/focus lifecycle |
| risk.test | high | Requires deterministic hold cancellation, concurrent HTTP deduplication, and mock coverage of externally sourced outcomes |
| risk.security_or_contract | high | OAuth credentials authorize upstream account mutation; strict origin validation and sanitized responses are required |

## Phases

### Phase 1: Backend Codex reset-credits OAuth client/routes and Plan Usage resets modal

Deliver end-to-end read and hold-to-confirm redeem integration for Codex `rate-limit-reset-credits` across all Codex account slots inside the Plan Usage dialog.

1. **Slot-aware Codex reset-credits OAuth client & RAM cache (`internal/wsdashboard/`):**
   - Extract/reuse the Codex `auth.json` credential loader (`plan_usage_probe.go:221-251`) to resolve credentials for any requested Codex `slot_id` (mapping a non-empty `slot_id` -> slot `ConfigDir` via `ResolveHarnessHome`; `"default"` (`wscred.DefaultAccountSlotID`) -> the implicit default Codex home; empty -> rejected, per `(2616)`) without mutating active slot state, rejecting API-key mode, malformed headers, or expired tokens.
   - Implement `GET https://chatgpt.com/backend-api/wham/rate-limit-reset-credits` (10 s timeout, configurable base URL for tests) with forward-tolerant JSON parsing and an in-memory slot/account-keyed cache (short TTL / manual refresh support, never persisted to `plan-usage.json`, invalidated on slot auth changes or redemption).
   - Implement `POST https://chatgpt.com/backend-api/wham/rate-limit-reset-credits/consume` sending `{credit_id, redeem_request_id}` (UUIDv4) with per-`(slot_id, credit_id)` in-flight deduplication so rapid double-submits cannot trigger duplicate upstream redemptions, normalizing snake_case/camelCase `ConsumeAccountRateLimitResetCreditOutcome` variants.

2. **Dashboard HTTP routes (`daemon_http.go`, `plan_usage.go`, new `plan_usage_codex_resets.go`):**
   - Register `GET /rail/usage/codex-resets` (required non-empty `slot_id` query param, `"default"` for the single-slot home, optional `refresh=1` with same-origin/refresh-header guard matching `/rail/usage`): returns sanitized JSON (`slot_id`, `available_count`, `credits[]` with `credit_id`, `status`, `title`, `description`, `reset_type`, `granted_at`, `expires_at`, `windows_reset`, `fetched_at`, and non-fatal `status_code`/`error_code` for expired/api-key/unavailable states). Never leaks raw tokens or raw account IDs.
   - Optionally expose cached non-blocking `codex_reset_credits` summary counts in `/rail/usage` (additive T0 field populated only from RAM cache / background refresh so `/rail/usage` latency never regresses).
   - Register `POST /rail/usage/codex-resets/consume` with strict mutation guards (`account_routes.go:87-109` + `inbox_routes.go:201` `sameOrigin`): validates `slot_id` (non-empty; must be `"default"` or a registered Codex slot ID) and `credit_id`, invokes upstream consume, invalidates the slot's RAM reset-credit snapshot, triggers immediate usage reprobe bypassing the 5-second forced debounce (`plan_usage_probe.go:62, 128`) for that slot, and returns the normalized outcome plus refreshed reset-credit/usage snapshots.

3. **Frontend Plan Usage resets modal & Codex row entry (`usage-popover.js`, `usage-popover-slots.js`, `usage.css`, `wsi18n/tables/*.json`):**
   - On every Codex row in `.usage-pop` (both single-account `.up-hr[data-k="codex"]` and each multi-slot `.up-acct-row[data-slot-harness="codex"]`), render an accessible reset-credits trigger beside `span.up-nc-r` (`↻ ...`) showing a compact count badge when `available_count > 0` (and still clickable to inspect/refresh credits on demand).
   - Clicking opens a dedicated **Resets modal** layered cleanly above `.usage-pop` (proper z-index, `role="dialog"`, `aria-modal="true"`, Escape close, backdrop click close, focus restoration to opener, borderless Material tonal styling per `dashboard-style.md`):
     - Header with slot label, refresh button, and close button.
     - Body listing each credit (`title`/`reset_type`, `windows_reset`, `granted_at`, localized `expires_at`, status badge) or clear empty / loading / auth-expired / error state.
     - For each `available` credit: a **`WsHoldConfirm` (1500 ms) Redeem button** (`hold-confirm.js`) with visual radial/progress fill, deterministic cancel on early release/pointerleave/blur/Escape, busy state preventing duplicate submission, localized outcome feedback (`redeemed`, `nothingToReset`, `noCredit`, `alreadyRedeemed`, `notReady`, `notFound`, `canceled`, HTTP error), and automatic refresh of both the resets modal and parent `.usage-pop` Codex bars.
   - Add all new i18n strings to all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/`.

4. **Verification:**
   - Go unit & HTTP tests (using `httptest.Server` mock upstream):
     - Active and inactive Codex slot `ConfigDir` resolution without active-slot mutation; API-key / expired-token rejection.
     - Forward-tolerant parsing of `rate-limit-reset-credits` and all consume outcome variants.
     - Strict `sameOrigin` / local-viewer / cross-site / bad-method / unknown-slot / empty-`slot_id` rejections on `POST /rail/usage/codex-resets/consume`.
     - Per-`(slot_id, credit_id)` duplicate-submit guard and post-consume 5-second debounce bypass.
     - Zero token / `ChatGPT-Account-Id` leakage in serialized responses.
   - `go test -race -count=1 ./internal/wsi18n/...` (all 11 locales).
   - Headless Chromium browser test covering single-slot and multi-slot Codex rows: opening resets modal, deterministic early-release cancellation (no `POST` sent), full 1.5 s hold completing `POST /rail/usage/codex-resets/consume` with explicit `slot_id` + `credit_id`, UI updating credit status + parent usage percentages, and non-200 / `nothingToReset` error feedback with button re-enable.
   - `TestCSSClassesDoNotCollideAcrossModules`, targeted `go test -race ./internal/wsdashboard ./internal/wscred`, and `GOOS=windows go vet ./internal/wsdashboard/... ./internal/wscred/...`.

## Execution Checkpoint — 2026-12-06

Phase 1 implementation is retained on `impl/develop/yoga-runt-uncle`; completion is blocked by the worker non-convergence rule, so no phase Result or closure is claimed.

- Backend: `7240d075`; frontend and 11 locales: `1b973b17`.
- Exact-base independent lite review: `3d720ba5e3323d4b5c701ebd32afdad076560ae8..1b973b17fc2f6bebfbd178b7e774097981744494`; artifact `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@58c41341/review-paths/1ae0f812-01-findings.md`. Zero Critical, three Important; all fixed in `9cf89e1d` with channel-controlled race tests and direct early-release/full-hold Chromium coverage. Lite policy permits no second review.
- Review fixes fence pre-invalidation GET coalescing/publication, fingerprint credentials when account_id is absent, and defer hold-hint redraw until the hold ends.
- Passed: targeted Codex reset `go test -race -count=1 -run TestCodexReset ./internal/wsdashboard`; reset-modal Chromium suite after fixes; original popover Chromium and 55 Node usage tests before fixes; frontend build and verify (1785 pass, 3 existing skips); full Windows amd64 `go vet ./...` after review fixes; wsi18n race and wscred race.
- Full `go test -race -count=1 ./internal/wsdashboard ./internal/wscred ./internal/wsi18n/...` failed: inherited Composer fixtures lack the Computer Use interceptor, new spinner violates infinite-animation budget, and default 10-minute package timeout expired while TestSessionFragmentTree was running. Removed the new spinner animation and repaired the shared composerToastPrelude plus close-request VM test fixtures; no production Computer Use fallback was added.
- Retry command `go test -race -count=1 -run 'TestComposer|TestConversationSendRearmsBottomFollow|TestCloseRequestComposerLifecycle|TestCSSInfiniteAnimationBudget|TestCodexReset|TestCSSClassesDoNotCollideAcrossModules' ./internal/wsdashboard` failed in TestComposerTextRefsBehavior / testdata/textrefs.test.cjs with the same `ReferenceError: composerComputerUseIntercept is not defined`. This second failure with the same inherited test-harness root cause triggers mandatory blocked/next:retry. No further repair attempted.
- Continuation: repair remaining isolated send fixtures' missing sibling/stub; run full affected race suite with a larger bounded package timeout, final Windows vet/frontend/browser/mechanical checks, then append Phase 1 Result and close via tickets.close/verify. The overlapping race rerun was stopped before it completed, not claimed as passing.
- Compatibility remains T0: reset snapshots and bindings stay RAM-only; plan-usage.json serialization is unchanged.
- omitted: phase Result and closure pending verification; no push, merge, release, or worktree release.
