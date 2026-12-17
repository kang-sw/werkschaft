---
title: pi.<size> 직접 호출 별칭(pi-rpc 매핑) 및 Tier Router·잔여 UI Pi 표기 통일
related:
  261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover: completed Pi SDK cutover establishing pi-rpc as the active bundled Pi runtime
  261214-chore-pi-sdk-ui-label-and-runtime-copy-cleanup: sibling UI/i18n copy cleanup (coordinates user-visible Pi strings; this ticket owns direct pi.<size> aliasing, Tier Router pi.* presentation, and the 5 remaining literal pi-rpc JS tooltip/graph surfaces)
  261214-epic-pi-sdk-multiplexer-bundle-and-pirpc-replacement: parent Pi SDK replacement effort
---

# Direct `pi.<size>` Call Alias (`pi-rpc` Mapping) and User-Facing Tier Router / Tooltip `Pi` Polish

## Background

Following the completed Pi SDK cutover (`261214-feat-pi-sdk-wsholdergo-shard-host-and-pirpc-cutover`), the bundled Pi runtime executes under the internal backend ID `pi-rpc` (`BackendPiRPC = "pi-rpc"`, `agents-plugin-tool/internal/wsagent/pirpc.go:28`), while dashboard badges and HUD already present the harness to users as `Pi` / `pi` (`HUDTierPolicy{Name: "pi", Lookup: "pi-rpc", Aliases: []string{"pi"}}` at `pirpc.go:165`; `.hb[data-h="pi-rpc"]::before { content: "Pi" }` at `dashboard.css:228-229`; `bucketName` at `dashboard-settings-rows.js:86`).

However, direct-call tokens such as `pi.small`..`pi.xlarge` are still rejected by `IsRetiredDirectTierHarness` (`agents-plugin-tool/internal/wsagent/retired_pi_tiers.go:23-29`, introduced in v0.53 commit `f6753ea3b6` to keep retired standalone Pi separate from legacy stored `pi -> werk` configs). As a result, calling `agent.spawn`, `config.resolve_agent`, the dynamic tier router, companion explicit tiers, or mini-assistant with `pi.<size>` fails with a retired or unregistered-harness error even though `pi-rpc.<size>` works and the UI displays `Pi`.

In parallel, five JavaScript files in the Tier Routing settings UI and compact composer still render literal `pi-rpc` (including `pi-rpc.<size>` tokens in the Tier Router graph/picker and raw harness tooltips) to humans, creating a visible mismatch with the `Pi` branding.

## Decisions

- **`(5476)=a` (Owner 2026-12-17) — Direct `pi.<size>` call alias across all direct-call surfaces, Tier Router `pi.*` display presentation, and 5 remaining UI `pi-rpc` tooltip surfaces.**
  - Accept direct-call `pi.<size>` tokens as an alias for `pi-rpc.<size>` across every direct-call surface: `agent.spawn`, `config.resolve_agent`, dynamic tier router (`internal/mcp/dynamic_tier_router.go`), companion explicit tier (`internal/wsagent/companion_tier.go`), and mini-assistant (`internal/wsagent/mini_assistant.go`, `internal/wsagent/mini_backend.go`, `internal/mcp/mini_tier_catalog.go`), plus any direct-call compat resolver (`internal/mcp/tier_routing.go`) where direct tokens enter resolution.
  - **Preserve stored legacy `pi -> werk` redirection and canonical `pi-rpc.*` config persistence:** Do NOT string-replace `pi-rpc` in stored configs or rewrite settings on load (downgrade safety). Stored `agents.tier.*.pi`, stored alias targets (e.g., `legacy-alias=pi.small`), and stored routing/bundle nodes referencing retired `pi` MUST continue redirecting to `werk` via `TierRuntimeHarness` (`retired_pi_tiers.go:16-21`, `:55-89`). Internal config keys, backend identifiers, and `agent.tiers` listing deduplication remain canonical `pi-rpc` (do not emit duplicate `pi.*` and `pi-rpc.*` entries in listings).
  - **User-facing Tier Router `pi.*` presentation:** Render active `pi-rpc.*` mappings and new-mapping options in the user-facing Tier Router UI as `pi.*` (and human-readable harness labels as `Pi`) strictly at the presentation layer while persisting and submitting canonical `pi-rpc.*` values underneath so older versions remain fully compatible on downgrade.
  - **Clean up remaining literal `pi-rpc` UI tooltip/label sites (5 JS files):** Format human-visible `pi-rpc` strings as `Pi` (or `pi.<size>` for Tier Router token labels) in:
    1. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-badges.js` (`:108-115`, `:481`)
    2. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-bundle-modal.js` (`:26-33`; keep retired option label `pi (retired -> werk)` distinct for legacy stored slots)
    3. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-bundle-matrix.js` (`:15-23`, `:224`)
    4. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers-graph.js` (`:73-79`, `:104`, `:144`, `:211-222`)
    5. `agents-plugin-tool/internal/wsdashboard/assets/dashboard-compact-composer.js` (`:392-396`)
  - *Rejected:*
    - `(5476)=b`: Restricting the `pi.<size>` direct alias to only `agent.spawn` and `config.resolve_agent` while keeping companion, mini-assistant, and dynamic tier router refused (leaves inconsistent direct-call behavior across surfaces).
    - `(5476)=c`: Retaining the v0.53 direct `pi.<size>` refusal and limiting work to the 5 UI tooltips (leaves `Pi` UI branding mismatched with invocation syntax).
    - Hard-renaming internal `pi-rpc` keys or mutating stored settings on load (explicitly rejected by Owner in `(5476)=a`: breaks downgrade compatibility and creates migration fragility).
- **Compatibility tier: T0 transparent.** Direct-call `pi.<size>` acceptance is additive on invocation inputs and resolves to canonical `pi-rpc.<size>` without changing stored config keys, wire schemas, or legacy `pi -> werk` redirection. UI formatting is presentation-only while continuing to store and submit canonical `pi-rpc.*` values, so older binaries read and write all shared configs and data identically with zero data loss or lockout.

## Constraints

- **Implementation manuals (read before editing matching paths):**
  - `agents-plugin-tool/`: `ai-docs/manuals/shipped-surface-boundary.md`, `ai-docs/manuals/release-compatibility.md`, `ai-docs/manuals/performance.md`, `ai-docs/manuals/testing.md`.
  - `agents-plugin-tool/internal/mcp/`: `ai-docs/manuals/ws-mcp.md`.
  - `agents-plugin-tool/internal/wsdashboard/assets/`, `agents-plugin-tool/internal/wsdashboard/generated_assets.go`: `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`.
- **Direct-call vs. stored-config boundary:** The `pi.<size> -> pi-rpc.<size>` mapping MUST apply only to direct invocation/resolution call tokens BEFORE `TierRuntimeHarness` runs. Never change `TierRuntimeHarness` (`retired_pi_tiers.go:16-21`), `tierBindings` (`:55-89`), `normalizedHarness` (`internal/wsconfig/config.go:777-794`), or `ownsSlot` (`internal/wsconfig/tier_slot_backend.go:5-15`) in a way that redirects stored `pi` configs away from `werk` or merges `pi` and `pi-rpc` config buckets.
- **No downgrade-breaking config mutation:** Never string-replace `pi-rpc` in persisted config files or rewrite stored settings on load; keep canonical `pi-rpc.*` in stored routing/bundle payloads and `config_registry.go` enums.
- **No duplicate tier listings:** `agent.tiers` and `TierSelectableHarnesses` must not emit duplicate `pi.*` and `pi-rpc.*` selectable rows.
- **Boundary with `261214-chore-pi-sdk-ui-label-and-runtime-copy-cleanup`:** All 11 `wsi18n` locale tables currently have zero literal `pi-rpc`; keep copy edits scoped to the 5 JS tooltip/graph surfaces above and avoid overlapping locale-wide copy sweeps owned by that sibling ticket.
- **Verification rules:** Follow `ai-docs/manuals/testing.md` (unified test wait criteria, OS/CI parity) and fast-verification-first frontend verification (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py`, `internal/frontendcontract`, targeted untagged `go test`; never unfiltered `go test -tags browser`). Keep `agents-plugin-tool/internal/wsdashboard/generated_assets.go` in sync if embedded assets change.

## Phases

### Phase 1: Direct `pi.<size>` Call Alias and User-Facing Tier Router / Tooltip `Pi` Polish

**Goals:**
1. **Direct-call `pi.<size> -> pi-rpc.<size>` alias across all direct invocation surfaces:**
   - Update direct-call tier token handling in `internal/wsagent/retired_pi_tiers.go` / `internal/wsagent/agent_tools.go` (covering `agent.spawn` and `config.resolve_agent`), `internal/mcp/tier_routing.go`, `internal/mcp/dynamic_tier_router.go`, `internal/wsagent/companion_tier.go`, `internal/wsagent/mini_assistant.go`, `internal/wsagent/mini_backend.go`, and `internal/mcp/mini_tier_catalog.go` so direct `pi.<size>` (and bare direct `harness="pi"` where an explicit direct-call harness parameter is accepted on those surfaces, while keeping stored profiles/config buckets unchanged) maps cleanly to `pi-rpc` BEFORE `TierRuntimeHarness` stored-config redirection.
   - Preserve exact stored-config redirection (`agents.tier.*.pi`, stored alias `legacy-alias=pi.small`, stored routing/bundle references to retired `pi` -> `werk`) and keep `agent.tiers` / `TierSelectableHarnesses` free of duplicate `pi`/`pi-rpc` rows.
   - Update pinned tests that currently assert direct `pi.<size>` refusal (`internal/wsagent/retired_pi_tiers_test.go`, `internal/mcp/tier_routing_test.go`, `internal/mcp/dashboard_tier_routing_test.go`, `internal/wsagent/harness_name_scan_test.go`, `cmd/ws-mcp/companion_tiers_test.go`, plus dynamic-router and mini-assistant tests) and add explicit regression tests confirming BOTH direct `pi.<size> -> pi-rpc.<size>` resolution AND unchanged stored `pi -> werk` redirection.
2. **User-facing Tier Router `pi.*` presentation and 5 remaining literal `pi-rpc` JS tooltips:**
   - Introduce or reuse a small shared harness/token display helper across the 5 JS surfaces (`dashboard-settings-tiers-badges.js`, `dashboard-settings-tiers-bundle-modal.js`, `dashboard-settings-tiers-bundle-matrix.js`, `dashboard-settings-tiers-graph.js`, `dashboard-compact-composer.js`) so:
     - Human-facing harness tooltips and `aria-label` values display `Pi` instead of literal `pi-rpc` (while keeping the retired stored-slot option label `pi (retired -> werk)` visually distinct in `dashboard-settings-tiers-bundle-modal.js`).
     - Tier Router graph/picker option labels, route target text, and binding text display `pi.<size>` for active `pi-rpc.<size>` mappings/selections while keeping underlying `<option value>`, DOM `data-*` wire values, and saved config payloads as canonical `pi-rpc.*`.
   - Regenerate embedded dashboard assets (`python scripts/generate-package-assets.py`) if required and update/add targeted JS/Go tests (including tier-routing asset/contract checks and tooltip/display assertions confirming `pi.*` / `Pi` rendering with canonical `pi-rpc.*` round-trip persistence).

**Verification:**
- Targeted Go tests covering `internal/wsagent`, `internal/mcp`, `internal/wsconfig`, `cmd/ws-mcp`, `internal/frontendcontract`, and `internal/wsdashboard` (run in the remote build environment), verifying:
  - Direct `pi.small`..`pi.xlarge` resolves to `pi-rpc.small`..`pi-rpc.xlarge` across `agent.spawn`, `config.resolve_agent`, dynamic tier router, companion explicit tier, and mini-assistant.
  - Stored `agents.tier.*.pi`, stored alias `legacy-alias=pi.small`, and stored routing nodes targeting `pi` still resolve to `werk`.
  - `agent.tiers` and dashboard tier-routing view emit no duplicate `pi`/`pi-rpc` selectable rows and persist canonical `pi-rpc.*` values.
  - `TestTestwaitRatchet` and `TestWindowsTestStaticGuards` pass.
- Fast frontend checks (`node frontend/build.mjs --install`, `npm run --prefix frontend verify`, `python scripts/generate-package-assets.py`, targeted tier-routing/composer unit or browser repro test if applicable) confirming `Pi` tooltips and `pi.*` Tier Router display labels with canonical `pi-rpc.*` payload submission.
