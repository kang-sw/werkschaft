---
title: "Pi OAuth 슬롯 OpenRouter 잔액·한도 조회, 키 지문 귀속 및 리셋 시각 노출"
sage-review-design: completed
sage-review-completeness: completed
blocked-by:
  - 261217-feat-pi-sdk-openrouter-usage-and-account-integration
  - 261216-feat-pirpc-openrouter-actual-cost-ledger
related:
  261217-feat-pi-sdk-openrouter-usage-and-account-integration: origin - introduced OpenRouter API-key probing, key-fingerprint attribution, and Usage card while restricting Pi probing to api_key only under (5499)
  261216-feat-pirpc-openrouter-actual-cost-ledger: related - established Pi-RPC provider_actual cost ledger in harness_cost_events
sage-review-design-reviewed: 49e51269feab32e8
sage-review-completeness-reviewed: 49e51269feab32e8
completed: 2026-12-20
---

# Enable OpenRouter Balance/Limit Probing, Key-Fingerprint Attribution, and Reset Metadata for Pi OAuth Slots

## Background

Read-only code audit and a zero-cost live probe on 2026-12-20 established three facts about OpenRouter cost tracking for Pi OAuth credentials. Live-response contents and local database counts below are Owner-supplied historical evidence; this fact pass inspected only HEAD b0b0bca8c2, without inspecting credentials or repeating the probe.

1. **Per-request actual cost tracking already works.** Pi-RPC emits `totalFromProvider: true` with OpenRouter's billed `usage.cost` (`agents-plugin-tool/internal/wsagent/pirpc_usage.go:19-40`), and local `metadata.sqlite` (`harness_cost_events`) already records `provider_actual` cost rows (`openrouter/deepseek/deepseek-v4.1-flash-1214`: 19,263 rows, `$18.49`; `openrouter/meta/muse-ember-1.1`: 8,558 rows, `$4.21`; zero `provenance=none` rows).
2. **Account balance, key limits, and key-fingerprint attribution were intentionally skipped for Pi OAuth under `261217` (`(5499)`).** Existing probing (`agents-plugin-tool/internal/wscred/openrouter_usage.go:16-18,117-197`), key-fingerprint attribution (`openrouter_usage.go:26-35,85-99`, `wsmeta/openrouter_usage.go:43-52`), and the Usage dashboard card (`wsdashboard/plan_usage_openrouter.go:25-41,248-276`, `openrouter_probe.go:415-432`, `assets/usage-werk.js:71,1052`) already work for literal API keys, while `pi_openrouter.go:13-17,57-59,75-85,91-98` and `pi_providers.go:30-32,89-92` explicitly skip `type == "oauth"` entries and return an empty fingerprint `""`.
3. **Zero-cost live probe (`(6220)=a`, 2026-12-20) proved Pi OAuth `access` tokens work on both endpoints.** Inspecting `/Users/kang-sw/.pi/agent/auth.json` (`type: "oauth"`, keys `access, expires, refresh, type`; `access` is an `sk-or-v1`-prefixed token of length 73, `is_management_key: false`) showed:
   - `GET /api/v1/key` returned **HTTP 200** with `limit`, `limit_remaining`, `limit_reset` (`"weekly"`), `usage`, `usage_daily`, `usage_weekly`, `usage_monthly`, `is_free_tier`, and `effective_budget` (`limit_usd`, `spend_usd`, `remaining_usd`, `reset_interval`, `resets_at`).
   - `GET /api/v1/credits` also returned **HTTP 200** with `total_credits` and `total_usage` (wallet balance = `total_credits - total_usage`).

## Decisions

- **Enable Pi OAuth slots on the OpenRouter usage probe & attribution path and surface key reset metadata (`(6222)=a`, extending/reversing `261217` `(5499)` OAuth exclusion):**
  - Include Pi `type == "oauth"` OpenRouter credentials in `ProbePiOpenRouterUsage` (`/api/v1/key` + `/api/v1/credits`), slot verification/balance/recheck summaries, and SHA-256 key-fingerprint attribution.
  - Parse and surface `/api/v1/key` reset metadata (`limit_reset` and `resets_at`) on the OpenRouter Usage UI when present.
  - *Rejected:* `(b)` minimal scope enabling only `/key` + `/credits` probing and fingerprint attribution without exposing `limit_reset`/`resets_at`; `(c)` retaining `(5499)` API-key-only probing and closing without OAuth balance/limit visibility.
- **Strict read-only boundary on Pi `auth.json` and graceful expiry/auth degradation:**
  - Werkschaft reads Pi's `auth.json` `access` and `expires` fields strictly read-only; it must never write to `auth.json` or attempt OAuth token refresh itself (upstream Pi owns OAuth login and refresh).
  - If `access` is empty, `expires` is already in the past, or `/api/v1/key` returns `401`/`403`, degrade gracefully to an expired/unverified state without blocking sessions or adding retry loops, and preserve the existing viewer-driven 10-minute debounce (`plan_usage_openrouter.go:14,66-82`, zero background polling when no viewer is active).
  - Never log, persist in SQLite/JSON, or emit raw OAuth `access` or `refresh` tokens in tool outputs, errors, or dashboard payloads.
- **Preserved `/credits` restriction fallback and per-token fingerprint attribution:**
  - Keep existing `401`/`403` handling on `GET /api/v1/credits` (`CreditsRestricted = true`) so OAuth or API keys that lack credits access still display `/api/v1/key` limits and spend cleanly without errors.
  - Compute SHA-256 over the trimmed OAuth `access` string using the existing fingerprint helper (`openrouter_usage.go:26-35`) for both Pi usage probes and Pi-RPC cost-event attribution (`pirpc_usage.go:46-62`). Preserve the existing `261217` policy that distinct literal keys/tokens are not merged across rotations.
- **Compatibility tier: T0 transparent:**
  - Only adds optional `omitempty` JSON reset fields ((6223) defines casing per response) to OpenRouter usage response structs and extends in-memory credential reading for Pi OAuth slots.
  - No SQLite schema change (fingerprints are resolved through the additive `harness_cost_event_kinds` mapping joined by `encoded_kind = c.event_kind`, rather than a direct `harness_cost_events.key_fingerprint` column: `agents-plugin-tool/internal/wsmeta/openrouter_usage.go#L43-L51`), no MCP tool argument or `/mcp` hello change, no config/rsrc manifest change, and no writes to Pi `auth.json`.

- **(6223), technical, auto-confirmed from fact-population gap — additive reset wire names:** Use `limitReset` / `resetsAt` in `/rail/usage` key entries and `limit_reset` / `resets_at` in wscred safe snapshots and Pi provider summaries, following each existing response's casing. All are optional strings with `omitempty`; no new mandatory fields. Rejected: imposing snake_case on the existing camelCase rail response or a new reset sub-object, which adds an unnecessary parallel convention.
- **(6224), technical, auto-confirmed from fact-population gap — expiry and existing verification states:** For a nonempty literal OAuth `access`, compare a present valid Unix-millisecond `expires` against an injectable clock; equality counts as expired (`expires <= now`). Missing/null expiry permits the ordinary `/key` validity check; malformed/non-finite expiry and elapsed expiry yield `unverified` without a network probe. Empty access also yields `unverified`. `/key` 401/403 remains `rejected`; `/credits` 401/403 remains a verified key with restricted credits. Reuse existing verification states over introducing `expired`, preserving the current wire/UI state vocabulary. Clear stale balance/reset summaries when credentials become ineligible, without blocking sessions or refreshing credentials. The pinned SDK unit is verified below; use deterministic boundary fixtures. Rejected: guessing a timestamp unit, treating malformed expiry as valid, adding a new wire state, or refreshing upstream credentials from Werkschaft.
- **(6225), technical, auto-confirmed as part of the reset-parsing gap — per-field metadata fallback:** Prefer a valid nonempty direct `data.limit_reset` / `data.resets_at`; independently fall back to `data.effective_budget.reset_interval` / `.resets_at` when the corresponding direct value is absent, null, empty or invalid. Omit invalid/absent metadata; validate timestamps as RFC3339 and retain forward-compatible nonempty cadence strings, rendering unknown cadence safely as text. Do not alter monetary limits/spend using `effective_budget`; it supplies reset metadata only. Rejected: replacing a complete direct pair wholesale or deriving a reset time from cadence, which would overwrite authoritative fields or invent provider data.

## Constraints

- Convention: `ai-docs/manuals/shipped-surface-boundary.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/release-compatibility.md` (declared for `agents-plugin-tool/internal/`)
- Convention: `ai-docs/manuals/performance.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/testing.md` (declared for `agents-plugin-tool/`)
- Convention: `ai-docs/manuals/frontend-authoring.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/dashboard-style.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: `ai-docs/manuals/live-ui-workflow.md` (declared for `agents-plugin-tool/internal/wsdashboard/assets/`)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- **Zero unsolicited network polling (`performance.md`; `agents-plugin-tool/internal/wsdashboard/plan_usage_openrouter.go#L14-L14,L66-L82`):** Maintain viewer-driven 10-minute debounced OpenRouter probing; do not introduce background timers or per-turn network calls. The former shorthand `261127` was not a unique ticket stem.
- **No secret leakage:** Never expose or persist raw OAuth `access`/`refresh` tokens in logs, diagnostics, tests fixtures beyond fake sentinels, or API payloads.
- **Unified test wait criteria:** All new or modified Go/JS tests follow `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`.

## Verified Tree Evidence and Review Gaps

- The OAuth exclusion lives in `agents-plugin-tool/internal/wscred/pi_openrouter.go#L57-L59` and the dashboard's `piSnapshotHasOpenRouterAPIKey` gate (`agents-plugin-tool/internal/wsdashboard/openrouter_probe.go#L391-L398`). `pi_providers.go` lists both credential types but obtains the fingerprint through the API-key-only helper (`agents-plugin-tool/internal/wscred/pi_providers.go#L89-L106`).
- Consumption-time attribution also requires `agents-plugin-tool/scripts/pi-sdk-poc/model-metadata.mjs#L51-L85`: its getAuth wrapper accepts only `result.source === "stored credential"`. `agents-plugin-tool/scripts/pi-sdk-poc/verify.mjs#L167-L174` explicitly asserts no fingerprint for source `OAuth`. Retire that OAuth exclusion while preserving caller-override, environment-only and non-OpenRouter exclusions. `agents-plugin-tool/internal/wsagent/pirpc_usage.go#L42-L73` validates the supplied fingerprint; it does not derive one by reading credentials. Preserve consumption-time identity rather than rereading auth.json for delayed events.
- Retire API-key-only summary/UI gates in `agents-plugin-tool/internal/wsdashboard/account_pi_providers.go#L358-L358` and `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-pirpc.js#L368-L368`. Existing routes are GET /api/account/pi/providers and POST /api/account/pi/openrouter/recheck with slot-only input (`account_pi_routes.go#L62-L62,L100-L100`, `account_routes.go#L13-L13`, relative to the same dashboard directory). GET /rail/usage is registered in `agents-plugin-tool/internal/wsdashboard/daemon_http.go#L132-L132`.
- Current reset fields are absent from OpenRouterKeyLimits and its decoder (`agents-plugin-tool/internal/wscred/openrouter_usage.go#L39-L47,L240-L264`). The decoder uses a `data` envelope: direct fields mean `data.limit_reset` and planned `data.resets_at`; nested fallback means `data.effective_budget.reset_interval` and `data.effective_budget.resets_at`. The supplied probe establishes a nested reset timestamp, not direct data.resets_at; timestamp format and direct-field availability were not independently verified.
- Existing rail fields use camelCase, including limitRemaining and creditsRestricted (`agents-plugin-tool/internal/wsdashboard/plan_usage_openrouter.go#L25-L41`), while Pi summary fields use snake_case (`agents-plugin-tool/internal/wscred/pi_providers.go#L16-L22`). (6223) preserves these conventions. Existing verification renders rejected/unverified (`agents-plugin-tool/internal/wsdashboard/openrouter_probe.go#L400-L445`); (6224) reuses those states and defines missing/malformed expiry.
- Pinned SDK 1.5.2 is recorded in `agents-plugin-tool/scripts/pi-sdk-poc/manifest.json#L467-L469,L503-L510`. Offline inspection of `git show HEAD:agents-plugin-tool/internal/wspiruntime/sdk/pi-mux-host.mjs.gz | gzip -dc` establishes Unix-millisecond expiry: decompressed L423, function `uUn`, compares `Date.now()+o >= u.expires`, with `lUn=300*1e3`. OpenRouter key exchange returns `expires:Number.MAX_SAFE_INTEGER` (9007199254740991), `access:a.key`, and empty refresh; its refresh callback returns the credential unchanged (decompressed L75, search `expires:Number.MAX_SAFE_INTEGER` and `name:"OpenRouter OAuth"`). Treat this maximum-safe sentinel as a future numeric expiry without narrowing or converting the whole timestamp to a duration. Decision (6224) deliberately uses local `expires <= now`, not the SDK proactive five-minute refresh margin.
- The same artifact proves the consumed OAuth shape: `oUn` routes stored OAuth credentials to `uUn`, which returns `{auth:await n.toAuth(l),source:"OAuth"}` (decompressed L423); OpenRouter `toAuth(t)` returns `{apiKey:t.access}` (L75). The underlying model runtime preserves this result and auth.apiKey (L425, search `async getAuth(e,n)`), as does the coding-agent wrapper (search `async getAuth(e,n={})` in the decompressed artifact). Thus the consumption wrapper must capture `result.auth.apiKey` with `result.source === "OAuth"`. SDK resolution owns its refresh path before returning; the Werkschaft read-only usage probe must not invoke SDK getAuth/refresh.
- Old assertions to update include missing OAuth summaries in `agents-plugin-tool/internal/wsdashboard/account_pi_openrouter_test.go#L278-L301,L542-L548`, OAuth recheck returning credential_missing at L478, and the SDK exclusion above. Existing frontend coverage includes `agents-plugin-tool/internal/wsdashboard/usage-werk.test.js`.
- T0 source evidence: old readers decode only known key fields (`agents-plugin-tool/internal/wscred/openrouter_usage.go#L240-L264`) and old UI reads known metrics (`agents-plugin-tool/internal/wsdashboard/assets/usage-werk.js#L1045-L1059`); optional reset fields can be ignored. Native auth.json remains unchanged. Existing persisted identity joins remain unchanged (`agents-plugin-tool/internal/wsmeta/openrouter_usage.go#L43-L51`). On reopening the new version, optional metadata can be reprobed; the plan specifies no reset metadata persistence or SQLite migration. Final source-backed compatibility verification must cover the implementation as landed.
- Both declared related tickets were read in full and are done. Open ticket 261122-feat-ws-dashboard-session-stats overlaps general cost display but does not own OAuth probing or reset metadata. No pending predecessor blocks the named implementation paths.

| relation | declared as | status |
|---|---|---|
| 261217-feat-pi-sdk-openrouter-usage-and-account-integration | blocked-by, related | done |
| 261216-feat-pirpc-openrouter-actual-cost-ledger | related | done |

## Prior Decisions

- Owner-confirmed (6222)=a supersedes the OAuth-exclusion portions of (5499), fbc1f85c and 289a7bcb below. Their other compatibility, consumption-time identity and no-refresh constraints remain in force.

- 261217-feat-pi-sdk-openrouter-usage-and-account-integration (2026-12-18, commit): "Compatibility tier T0 (additive schema-v1 SQLite tables & optional JSON rail fields; base/head downgrade/reopen carry-fold preserved)." — bearing: constrains
- 843e30fc (2026-12-18, commit): "verification-only Pi OpenRouter recheck notifications must refresh viewers without invalidating warm workers" — bearing: constrains
- fbc1f85c (2026-12-18, commit): "Require API-key metadata so OAuth and older servers keep the original controls." — bearing: constrains
- f1813df2 (2026-12-18, commit): "Capture the stored OpenRouter API key fingerprint at actual SDK credential resolution" — bearing: constrains
- 289a7bcb (2026-12-18, commit): "Read Pi's literal auth.json openrouter api_key only; ignore OAuth" — bearing: constrains
- 261216-feat-pirpc-openrouter-actual-cost-ledger (2026-12-18, commit): "Ticket 261216-feat-pirpc-openrouter-actual-cost-ledger closed to .done/" — bearing: supports
- 0c5f422e (2026-12-17, commit): "preserving zeros separately from missing fields" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | wscred, SDK model-metadata.mjs, wsagent and wsdashboard paths above |
| scope.surface | cross-module | Credential discovery, consumption identity and dashboard JSON |
| scope.new_public_symbol | yes | Optional reset fields on exported OpenRouterKeyLimits and response payloads |
| scope.new_type_contract | yes | Reset metadata and OAuth eligibility extend existing response contracts |
| scope.test_surface | existing | pi_openrouter_test.go, account_pi_openrouter_test.go, usage-werk.test.js and SDK verify.mjs |
| complexity.reuse_points | confirmed | OpenRouterFingerprint, probeOpenRouterUsageWithKey, keyed probe coordinator and Usage renderer |
| complexity.side_effect_risk | high | Uses OAuth tokens for network requests and persists attributed cost events |
| risk.correctness | high | Consumption-time identity must survive rotation and delayed events |
| risk.fit | moderate | API-key gates span Go, SDK capture and Settings UI |
| risk.test | high | Expiry, reset parsing, restricted credits, rotation and old-client behavior require coverage |
| risk.security_or_contract | high | Secret handling and additive JSON compatibility span SDK and dashboard |

## Phases

### Phase 1: Pi OAuth OpenRouter probing, key-fingerprint attribution, and reset metadata display

Implement (6223)–(6225) across credential, SDK, dashboard and tests; the requirements below use provider snake_case names descriptively, while each API emits the casing in (6223).

1. **Pi OAuth credential reading & `/key` reset parsing (`agents-plugin-tool/internal/wscred/`):**
   - Update Pi OpenRouter credential helpers (`pi_openrouter.go`, `pi_providers.go`) to read `type == "oauth"` `access` (and check Unix-millisecond `expires` when present, preserving the 9007199254740991 no-expiry sentinel verified above) strictly read-only for probing, verification, and SHA-256 key-fingerprint derivation; retire the OAuth-skip early returns introduced under `261217` (`(5499)`).
   - Extend `openrouter_usage.go` `/api/v1/key` response decoding to capture optional `limit_reset` (string, e.g. `"daily"`, `"weekly"`, `"monthly"`) and `resets_at` (RFC3339 timestamp string, reading top-level or `effective_budget.resets_at` / `effective_budget.reset_interval` when top-level fields are omitted).
   - Preserve existing `401`/`403` handling on `/api/v1/credits` (`CreditsRestricted = true`) and graceful expired/rejected reporting when OAuth `expires` is elapsed or `/api/v1/key` returns `401`/`403`.
2. **Pi-RPC attribution & dashboard usage wiring (`agents-plugin-tool/internal/wsagent/`, `agents-plugin-tool/internal/wsdashboard/`):**
   - Ensure the SDK consumption-time wrapper (`agents-plugin-tool/scripts/pi-sdk-poc/model-metadata.mjs#L51-L85`) captures the resolved OAuth `result.auth.apiKey` when `result.source === "OAuth"` and supplies its fingerprint to Pi-RPC OpenRouter cost-event recording (`pirpc_usage.go#L42-L73`, which validates rather than derives fingerprints) so local `harness_cost_events` join cleanly with the probed OpenRouter key card.
   - Retire API-key-only gates in `piSnapshotHasOpenRouterAPIKey`, `account_pi_providers.go`, and `dashboard-settings-account-pirpc.js`; preserve guarded slot-only recheck semantics, login/logout invalidation, and the existing no-warm-worker-eviction behavior.
   - Keep credential identity separate from current probe eligibility so elapsed/malformed OAuth remains a present provider with an `unverified` summary. Re-evaluate expiry as time advances even when auth.json bytes and fingerprint do not change; clear only that slot's stale summaries, preserving shared-key/unified-entry state and historical consumed-token attribution.
   - Wire Pi OAuth slots through `openrouter_probe.go` and `plan_usage_openrouter.go` so OAuth slots support verification, balance/limit display, manual recheck, and `limit_reset` / `resets_at` fields in the `/rail/usage` JSON payload.
3. **Usage UI reset metadata & OAuth slot rendering (`agents-plugin-tool/internal/wsdashboard/assets/usage-werk.js` and related assets/i18n if needed):**
   - Display `limit_reset` (e.g., weekly/daily/monthly cadence) and localized `resets_at` timestamp alongside the OpenRouter key limit/remaining readout when present, keeping layout consistent with `dashboard-style.md`.
   - Include reset metadata in the existing OpenRouter KPI memoization key (`usage-werk.js`, search `JSON.stringify([sc.orEntry?.status`, currently L1017-L1019) so reset-only updates and removals repaint.
   - Ensure Pi OAuth slot summaries render balance, limit remaining, `Credits restricted` pill when applicable, and expired/recheck status cleanly.
4. **Tests & verification:**
   - Update and add Go unit tests in `internal/wscred/`, `internal/wsagent/`, and `internal/wsdashboard/` (including updating the `261217` OAuth-skip assertions in `account_pi_openrouter_test.go` / `pi_openrouter_test.go`) covering:
     - Pi OAuth valid `access` token probing `/key` (200) + `/credits` (200) and `/credits` (403 -> `CreditsRestricted = true`).
     - Deterministic Unix-millisecond expiry before/equal/after now, missing/null/malformed expiry, empty access and the exact Number.MAX_SAFE_INTEGER sentinel 9007199254740991 (no integer narrowing or timestamp-to-duration overflow); verify (6224) state mapping, zero upstream calls for ineligible credentials, stale summary invalidation, zero writes to `auth.json`, and no token leakage. Cover `/key` 401/403 and `/credits` 401/403 separately.
     - Advance the injectable clock across expiry without changing auth.json; assert present-but-ineligible providers retain an unverified summary, raw identity/history remains stable, and shared-key/other-slot summaries remain isolated. Exercise reset-only updates/removal through UI memoization.
     - SHA-256 key-fingerprint attribution joining Pi OAuth `harness_cost_events` with probed slot usage, and keeping distinct tokens unmerged.
     - `/api/v1/key` parsing of `limit_reset` and `resets_at` (including `effective_budget` fallback and `null`/absent handling).
   - Regenerate the tracked SDK bundle from the changed wrapper using the existing SDK build/verification pipeline; verify generated artifacts are current.
   - Update SDK `verify.mjs` OAuth-exclusion assertions and test the verified pinned-SDK OAuth result shape (`source: "OAuth"`, `auth.apiKey` equal to consumed credential access) offline with fake sentinels, message/compaction consumption-time fingerprints, rotation, delayed events and preservation of caller-override/environment-only/non-OpenRouter exclusions. Include T0 old-client decoding and new-version reprobe after reopen, unchanged SQLite identity storage, credential-byte immutability and secret exclusion from errors/API/storage.
   - Add/update frontend unit tests covering (6223) casing, direct/nested/partial/conflicting reset metadata, absent/null/invalid timestamps, unknown cadence, localized timestamp rendering and OAuth slot verification/recheck, including expired and restricted states. Follow the existing frontend build/verify, asset-sync, frontend-contract and all-locale parity gates in the declared manuals.
   - Carry forward (5458)=a UI reuse from 261217; no separate approved mockup exists. Capture Usage and Pi Accounts OAuth valid/expired/rejected/restricted states and compare side by side with the existing `usage-werk.js` OpenRouter key-limit readout and `dashboard-settings-account-pirpc.js` badge/recheck layout; record capture paths and comparison in Result. Link any subsequently approved visual reference by tracked path and compare against it.
   - Run targeted Go/Node checks and heavy `-race` package runs (`./internal/wscred/...`, `./internal/wsdashboard/...`, `./internal/wsagent/...`) separately via `ws/exec.locked`.

### Result (0b912c5619) - 2026-12-20

Pi OAuth OpenRouter credentials now support viewer-driven balance, key limits, reset metadata and guarded recheck. The probe reads Pi credentials without writing or refreshing them. It checks expiry separately from identity, rechecks eligibility after in-flight work and isolates slots sharing a fingerprint. The discovery worker checks for external replacements on the next viewer read after one minute. It preserves the ten-minute network debounce and avoids network activity on idle invalidation.

The pinned SDK captures the resolved OAuth access fingerprint at consumption (`scripts/pi-sdk-poc/model-metadata.mjs:72`). The existing Go validator accepts that identity for delayed messages and compactions. Localized reset metadata updates and removals repaint the Usage card. Pi Accounts reuses its verification states and controls.

**T0 compatibility.** Under `agents-plugin-tool/internal/`, the optional fields in `wscred/openrouter_usage.go:42-43`, `wscred/pi_providers.go:22-23` and `wsdashboard/plan_usage_openrouter.go:31-32` preserve the existing casing. The base reader at `d32bfd6875:agents-plugin-tool/internal/wsdashboard/assets/usage-werk.js:1045-1059` reads only known metrics. `wsmeta/harness_cost_write.go:276` and `wsmeta/openrouter_usage.go:49,57` retain the encoded-kind mapping and joins. The old-client decode and SQLite reopen tests verified that persisted identities survive and a fresh probe recovers reset metadata. Pi auth bytes remained unchanged.

**Verification**

- SDK rebuild and parity, offline verification under Node 25.9 and Electron 45.3.2, and the Go SDK/bundle checks passed. The decompressed hash matches the manifest. Tests used synthetic credentials and local fixtures only.
- Focused Go, wait and OS guards, 46 UI tests, frontend build and verify (7,148 passed, six unrelated optional skips), generated package parity, frontend contracts and all 11 locales passed. Final checks emitted zero warnings except the expected agent compaction diagnostics below.
- Separate race runs covered wscred, wsagent and wsdashboard. After a Git process startup timeout, the 39 wsagent batches covered all 3,503 tests with seven opt-in/helper skips and 33 expected compaction warning messages. A mailbox wait timeout passed alone and in its repeated 91-test batch. After repairing the shared Settings label check, the final dashboard batches covered all 3,900 default tests (3,892 passed and eight skipped). After the test-only repair, both affected tests and the isolated idle-invalidation case passed five times under the race detector. The static guards passed again.
- The shard runner additionally enabled heavy and browser tags. Its extra lane failed on absent Playwright configuration and two migration fixtures outside the change. The unchanged `dashboard-stream.js:1365` reads a flag missing from `frontend-rail-row-signals.test.js:52-69`. Its second request at lines 1522–1547 exceeds the stub in `stream_page_browser_test.go:164-170`. With isolated Chromium configured, Usage passed and Accounts passed on repeat after a response disposal during harness teardown.
- Compared `/private/tmp/pi-oauth-usage.wKwq8t/comparison.png` (Pi OAuth, right) vs the existing API-key readout and controls at `d32bfd6875` (left, original capture `/private/tmp/pi-oauth-usage.wKwq8t/before.png`). The valid, expired, rejected and restricted states match the existing layout. `/private/tmp/pi-oauth-usage.wKwq8t/long.png` confirmed the repaired long cadence wraps without clipping. No live daemon, live-source or provider call was needed.
- Full independent review of `d32bfd6875..379d2b81ff` covered correctness, fit, tests and performance. Round 2 confirmed the epoch-aware discovery barrier in `379d2b81ff..0b912c5619` closes the idle-invalidation test gap. All four read-only reviewers recorded clean receipts for `d32bfd6875..0b912c5619` with no escalation. The two independently loaded UI scripts retain local reset formatters with locale parity tests, a minor maintenance tradeoff.
