---
title: "Pi SDK 도입 후 UI·i18n의 잔여 pi-rpc 및 구 Bun 다운로더 문구 정리"
parent: 261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement
blocked-by:
  - 261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover
---

# Mild UI and i18n Copy Cleanup for Remaining `pi-rpc` and Retired Bun Downloader Wording

## Background

During epic scoping (`(3966)=a`, `(3967)=a`), the owner decided to permanently preserve `"pi-rpc"` as the internal canonical harness ID (avoiding a T3 minor-version lock-out and `retired_pi_tiers.go` migration) and limit Child 3 to a mild, user-facing UI and i18n wording cleanup after Child 2 (`261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`) retires the standalone Bun `pi` downloader.

Pre-draft code auditing confirmed that most dashboard UI components (`dashboard-settings-rows.js:86`, `dashboard.css:219`, `usage-charts.js:11`, `usage-token-matrix.js:7`, `dashboard-settings-account-pirpc.js:404`, `frontend/src/remote-chat/ui-strings.ts:367`) already display `"Pi"`, and `wsi18n`, `dashboard-settings-catalog.json`, `config_tuning_catalog.go`, `*config-manifest.json`, and `*.tmpl` have zero literal `pi-rpc` / `Pi RPC` display labels. However, once Child 2 retires the Bun downloader, account settings copy (`dashboard-settings-account-pirpc.js` and `js.settings.account.pi_*` across all 11 locale tables) and any residual user-visible `pi-rpc` / Managed-Pi download/install messages should be polished to accurately describe the bundled Pi SDK / Electron-or-Node runtime.

## Decisions

1. **Preserve internal canonical ID `"pi-rpc"` permanently — UI copy only (`(3966)=a`, `(3967)=a`).**
   - Do **not** rename `BackendPiRPC = "pi-rpc"`, `LeadProfilePiRPC = "lead-pi-rpc"`, `slots/pi-rpc/`, `agents.tier.pi-rpc`, `data-h="pi-rpc"`, `data-k="pi-rpc"`, `data-slot-harness="pi-rpc"`, `/settings?section=account&provider=pi-rpc`, `retired_pi_tiers.go`, or `config_registry.go:947` schema bucket IDs.
   - Polish only human-facing display labels, status copy, tooltips, error messages, and i18n strings (e.g., removing obsolete Bun download/install wording and any residual `pi-rpc` phrasing shown to users).
   - *Rejected:* Hard renaming internal `"pi-rpc"` to `"pi"` — rejected to keep the entire epic strictly T0.
2. **Compatibility tier: T0 transparent.**
   - Presentation-only updates in `wsdashboard` assets / `wsi18n` tables (served by the same daemon binary, `ai-docs/manuals/release-compatibility.md:133`); zero changes to persisted configs, SQLite records, `/mcp` hello, or wire keys.

## Constraints

- **Required manuals:**
  - `ai-docs/manuals/config-settings-ui.md` (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*`)
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`)
- **11-locale i18n parity:** Every modified or added i18n key must be updated across all 11 locale tables under `agents-plugin-tool/internal/wsi18n/tables/` (`de`, `en`, `es`, `fr`, `it`, `ja`, `ko`, `pt-BR`, `ru`, `zh-Hans`, `zh-Hant`), and any modified settings description must refresh `internal/mcp/testdata/settings-description-digests.json`.

## Prior Art

- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-account-pirpc.js`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-rows.js:86`
- `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-catalog.json`
- `agents-plugin-tool/internal/wsi18n/tables/*.json` (`js.settings.account.pi_*`)
- `agents-plugin-tool/frontend/src/remote-chat/ui-strings.ts:367`

## Phases

### Phase 1: Audit and Polish User-Facing Pi Runtime & Label Copy Across Dashboard UI and All 11 Locales

#### Goals
1. Audit all user-visible Pi account/runtime strings in `dashboard-settings-account-pirpc.js`, `wsdashboard` templates/JS/frontend TS, and `wsi18n/tables/*.json` (`js.settings.account.pi_*` and any residual `pi-rpc` user-facing text) after Child 2 lands.
2. Update obsolete Bun standalone download/install copy and any remaining user-visible `pi-rpc` wording to reflect the bundled Pi SDK (Electron/Node) runtime across all 11 locale tables and regenerated frontend/package assets.
3. Verify zero internal `"pi-rpc"` canonical IDs, DOM/API selectors, config keys, or `retired_pi_tiers.go` entries were altered.

#### Verification
- `go test ./internal/wsi18n/... ./internal/mcp -run 'Test.*Settings|Test.*Digest|Test.*Manifest'` passes across all 11 locales.
- Dashboard settings UI tests (`dashboard-settings-account-pirpc` / Playwright or JS tests per Child 2's landed runtime endpoints) pass with zero `pi-rpc` internal-ID regression.
- Static guards (`TestTestwaitRatchet`, `TestWindowsTestStaticGuards`) pass.
