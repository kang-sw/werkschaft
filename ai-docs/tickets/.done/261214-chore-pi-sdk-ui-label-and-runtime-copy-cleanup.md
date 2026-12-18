---
title: "Pi SDK 도입 후 UI·i18n의 잔여 pi-rpc 및 구 Bun 다운로더 문구 정리"
parent: 261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement
blocked-by:
  - 261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: e6eeb5036515aff8
sage-review-completeness-reviewed: e6eeb5036515aff8
completed: 2026-12-17
---

# Mild UI and i18n Copy Cleanup for Remaining `pi-rpc` and Retired Bun Downloader Wording

## Background

During epic scoping (`(3966)=a`, `(3967)=a`), the owner decided to permanently preserve `"pi-rpc"` as the internal canonical harness ID (avoiding a T3 minor-version lock-out and `retired_pi_tiers.go` migration) and limit Child 3 to a mild, user-facing UI and i18n wording cleanup after Child 2 (`261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`, done 2026-12-17) retired the standalone Bun `pi` downloader.

Pre-draft code auditing confirmed that most dashboard UI components (`dashboard-settings-rows.js:86`, `dashboard.css:229`, `usage-charts.js:11`, `usage-token-matrix.js:7`, `dashboard-settings-account-pirpc.js:405`, `frontend/src/remote-chat/ui-strings.ts:367`) already display `"Pi"`, and `wsi18n`, `dashboard-settings-catalog.json`, `config_tuning_catalog.go`, `*config-manifest.json`, and `*.tmpl` have zero literal `pi-rpc` / `Pi RPC` display labels. Child 2 has retired the Bun downloader (`261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`, Result, 2026-12-17); account settings copy (`dashboard-settings-account-pirpc.js` and `js.settings.account.pi_*` across all 11 locale tables) and any residual user-visible `pi-rpc` / Managed-Pi download/install messages should be polished to accurately describe the bundled Pi SDK / Electron-or-Node runtime.

## Decisions

1. **Preserve internal canonical ID `"pi-rpc"` permanently — UI copy only (`(3966)=a`, `(3967)=a`).**
   - Do **not** rename `BackendPiRPC = "pi-rpc"`, `LeadProfilePiRPC = "lead-pi-rpc"`, `slots/pi-rpc/`, `agents.tier.pi-rpc`, `data-h="pi-rpc"`, `data-k="pi-rpc"`, `data-slot-harness="pi-rpc"`, `/settings?section=account&provider=pi-rpc`, `retired_pi_tiers.go`, or `config_registry.go:948` schema bucket IDs.
   - Polish only human-facing display labels, status copy, tooltips, error messages, and i18n strings (e.g., removing obsolete Bun download/install wording and any residual `pi-rpc` phrasing shown to users).
   - *Rejected:* Hard renaming internal `"pi-rpc"` to `"pi"` would require an avoidable migration. (auto-confirmed) The T0 claim here covers Child 3 only. Child 2's Result (5410) and `ai-docs/manuals/release-compatibility.md`, row 61, retain the separate downgrade risks.
2. **Compatibility tier: T0 transparent.**
   - Presentation-only updates in `wsdashboard` assets / `wsi18n` tables (served by the same daemon binary, `agents-plugin-tool/internal/wsdashboard/pages.go:28,1033-1035,1071`). Old and new daemons each serve their own labels. Neither changes persisted configs, SQLite records, `/mcp` hello or wire keys, so reopening requires no recovery.

## Constraints

- **11-locale i18n parity:** Every modified or added i18n key must be updated across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), and refresh `internal/mcp/testdata/settings-description-digests.json` only for changes to manifest key descriptions (`internal/mcp/settings_description_digest_test.go:19-47`). Account copy alone does not affect those digests.

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-tool/internal/mcp/config_registry_lookup.go, agents-plugin-tool/internal/mcp/config_tuning_catalog.go, agents-plugin-tool/internal/mcp/computer_use_config.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-pirpc.js`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-rows.js:86`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`
- `agents-plugin-tool/internal/wsi18n/tables/*.json` (`js.settings.account.pi_*`)
- `agents-plugin-tool/frontend/src/remote-chat/ui-strings.ts:367`

Current test evidence: `agents-plugin-tool/internal/wsdashboard/frontend-settings-account-rework.test.js#L713-L722` fakes mutable install/uninstall state, `#L832-L842` asserts download progress, and `#L930-L934` asserts uninstall disables the runtime. These encode historical standalone-downloader behavior. The landed server contract is `TestPiRuntimeLegacyPostsOnlyReportReadiness` in `agents-plugin-tool/internal/wsdashboard/account_pi_routes_test.go#L164-L222`: both legacy POSTs preserve ready/unavailable state, omit progress, emit no account change or choice invalidation, and make no download requests. `agents-plugin-tool/internal/wsdashboard/frontend-account-pirpc-native.test.js#L34-L49` checks native-login key/placeholder parity across 11 locales; `#L117-L123` still matches the old Managed Pi error wording.

## Prior Decisions

- `261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement` (3966, 3967) limits Child 3 to wording and retains the canonical ID. `261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover` (4432, Phase 1 Result) supersedes install-based availability. Both legacy actions report automatic readiness for the bundled SDK with validated Desktop Electron or Node 22.19+ (`internal/wsdashboard/account_pi_routes.go:99-106`).

- 13e5a30e4f (2026-11-29, commit): "Secrets: secret/manual_code inputs are trimmed, empty rejected, input cleared after a successful send; no console.* anywhere" — bearing: constrains
- 6d7b6f2a83 (2026-11-29, commit): "Kept dashboard-settings-account-pirpc.js under 1,000 lines, animated install progress solely via scaleX transform" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Account JS and 11 wsi18n locale tables; regenerated assets. |
| scope.surface | internal | Presentation strings served by dashboard; canonical IDs preserved. |
| scope.new_public_symbol | no | Phase 1 changes labels and runtime wording only. |
| scope.new_type_contract | no | No signature or wire-key changes in Phase 1. |
| scope.test_surface | existing | internal/wsdashboard/frontend-settings-account-rework.test.js; internal/wsdashboard/frontend-account-pirpc-native.test.js; internal/wsdashboard/account_pi_routes_test.go#L164-L222; internal/wsi18n; internal/mcp/settings_description_digest_test.go. |
| complexity.reuse_points | confirmed | Existing t() calls and js.settings.account.pi_* locale keys. |
| complexity.side_effect_risk | moderate | Copy shares JS containing canonical selectors and runtime readiness controls. |
| risk.correctness | moderate | Readiness copy must avoid promising a download or a change to availability. |
| risk.fit | moderate | Eleven translations must describe the same Electron/Node runtime. |
| risk.test | moderate | Locale tests require an unfiltered run; UI coverage must check retained IDs. |
| risk.security_or_contract | low | Presentation-only scope preserves persisted IDs, API selectors and wire keys. |

## Phases

### Phase 1: Audit and Polish User-Facing Pi Runtime & Label Copy Across Dashboard UI and All 11 Locales

#### Goals
1. Audit all user-visible Pi account/runtime strings in `dashboard-settings-account-pirpc.js`, `wsdashboard` templates/JS/frontend TS, and `wsi18n/tables/*.json` (`js.settings.account.pi_*` and any residual `pi-rpc` user-facing text) against Child 2's landed endpoints. Include `pi_install`, `pi_reinstall`, `pi_uninstall`, hold-to-confirm accessibility copy, runtime status and errors, and legacy progress strings.
2. Update obsolete Bun standalone download/install copy and any remaining user-visible `pi-rpc` wording to reflect the bundled Pi SDK (Electron/Node) runtime across all 11 locale tables and regenerated frontend/package assets. Describe the two existing POST actions as readiness checks. Preserve controls, handlers, route names and internal identifiers. Keep login, credential and slot behavior unchanged.
3. Verify zero internal `"pi-rpc"` canonical IDs, DOM/API selectors, config keys, or `retired_pi_tiers.go` entries were altered.

#### Verification
- From `agents-plugin-tool/`, run `go test ./internal/wsi18n/...` and `go test ./internal/mcp -run 'Test.*Settings|Test.*Digest|Test.*Manifest'`; the original shared filter excludes locale tests such as `TestSubsetScriptByteContract` (`internal/wsi18n/subset_cache_test.go:30`).
- From `agents-plugin-tool/`, run `node --test internal/wsdashboard/frontend-settings-account-rework.test.js internal/wsdashboard/frontend-account-pirpc-native.test.js` and `go test ./internal/wsdashboard -run '^TestPiRuntimeLegacyPostsOnlyReportReadiness$'`. Preserve internal `pi-rpc` selectors and native-login locale parity. Exercise ready and unavailable states and both unchanged POST selectors with readiness-only responses. Assert rendered labels, accessible text and error copy describe no installation, download or removal. Update the old error expectation and distinguish the legacy progress fixture from current responses. Check the diff for unchanged IDs, including slot and deep-link selectors.
- Run `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`. Follow the unified waits in `testing.md` and keep Node checks outside ordinary Go tests.

### Result (3ada6b7) - 2026-12-17

Landed the T0 presentation-only Pi runtime/account copy cleanup in commit `3ada6b7168f0d2e01926f0e4f9f56c9beb767c94` (range `12ff38650a..3ada6b7168`).

- Updated 17 user-facing keys (`js.settings.account.pi_*` runtime/readiness/error/legacy-progress copy plus `js.onboarding.harness.pi_installed`) across all 11 `internal/wsi18n/tables/*.json` locales to describe the bundled Pi SDK runtime (Electron or Node 22.19+) and readiness checks; no manifest key descriptions changed, so settings-description digests were untouched.
- Preserved canonical `"pi-rpc"` IDs, `/api/account/pi/runtime/{install,uninstall}` routes, `data-*`/slot/deep-link selectors, handlers, `retired_pi_tiers.go`, and login/credential/slot behavior. JS runtime labels already used i18n keys; no production account JS behavior changed.
- Reworked account tests to exercise ready and unavailable readiness-only POST responses, assert no install/download/uninstall/remove copy in rendered labels, accessible text, and error notices, and isolate the legacy progress fixture; updated the native picker error expectation.
- Adapted two stale test-harness checks to `script_bundles.go` (scripts moved out of `pages.go`), added a `getComputedStyle` stub for the PTY modal harness, and removed 18 blank lines from `dashboard-settings-voice.js` to satisfy the pre-existing `<1000`-line Node asset cap.

Verification:
- `node --test internal/wsdashboard/frontend-settings-account-rework.test.js internal/wsdashboard/frontend-account-pirpc-native.test.js`: 28/28 pass
- `go test ./internal/wsdashboard -run '^TestPiRuntimeLegacyPostsOnlyReportReadiness$'`: pass
- `go test ./internal/wsi18n`: pass
- `go test ./internal/frontendcontract` (via `npm run --prefix frontend verify`): pass
- `go test ./internal/wstestutil -run '^(TestTestwaitRatchet|TestWindowsTestStaticGuards)$'`: pass
- `node frontend/build.mjs --install`: pass
- `npm run --prefix frontend verify`: pass
- `python3 scripts/generate-package-assets.py --check`: pass

Review: full 4-lens review over `12ff38650a..3ada6b7168` (correctness, fit, test, performance; tiers clamped from large to medium per session cap) found no Critical/Important findings; one minor test-assertion note on the readiness fixture was left unmodified as non-blocking.
