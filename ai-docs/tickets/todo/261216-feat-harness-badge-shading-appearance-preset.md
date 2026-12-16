---
title: 외관 탭 하네스 뱃지 셰이딩 프리셋 선택기(S0~S7, 기본값 S7) 도입
---

# Appearance-Tab Harness Badge Shading Preset Selector (`S0`–`S7`, Default `S7`)

## Background

Werkschaft Dashboard renders harness badges (`.hb`, `.up-hb`, `.hud-emblem`) with flat single-tone fills across the session rail, usage panels, and composer HUD (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.css:218-247`, `usage.css:144-152`, `dashboard-composer.css:117-122`). An approved interactive visual mockup (`ai-docs/assets/mockups/261216/harness-badge-shading/index.html`) explored 8 shading styles (`S0` flat through `S7` matte satin) across square, rectangular, and text badges for both built-in and custom bundle harnesses. Because all 8 styles can be expressed purely through root attribute + CSS variables/rules (`data-hb-style="s0"`…`"s7"`), exposing them as a lightweight Appearance-tab selector with `S7` as the default gives users immediate texture customization without changing badge-rendering JavaScript or backend config schemas.

## Decisions

- **(5381) Apply shading uniformly to both custom bundle badges and the 5 built-in harnesses:** Confirmed by Owner (`(5381)=a`). Apply the active shading preset across `.hb` (including `[data-hb-bg]` custom badges and default `werk`/`pi`/`claude`/`codex`/`agy`), `.up-hb`, and `.hud-emblem` so rail, usage, and HUD badges maintain consistent material depth. *Rejected:* applying shading only to custom bundle badges while leaving default harnesses flat.
- **(5397) Browser `localStorage` Appearance-tab selector exposing all 8 presets (`S0`–`S7`), defaulting to `S7`:** Confirmed by Owner (`(5397)=a`, superseding `(5380)`). Store the selected preset in browser `localStorage` (matching existing Appearance-tab `ws_dashboard_fonts` and `ws.userAlert.soundEnabled` preferences in `dashboard-settings-appearance.js:335-350,937-959`), normalize missing or invalid values to `s7`, apply it as `data-hb-style="s0"..."s7"` on the document root (modeled after the messenger preset attribute pattern in `dashboard-settings-appearance-messenger.js:571-576`, `dashboard-companion-messenger-themes.css:2-13`), and broadcast updates across the settings iframe ↔ dashboard bridge (`dashboard-settings.js:321-338`, `dashboard-shell-bridge.js:239-242`, `dashboard.js`) for immediate live preview. *Rejected:* server-backed `wsconfig` (`dashboard-config-manifest.json`) storage; exposing only a 4-preset subset instead of all 8 `S0`–`S7` presets.
- **Visual reference:** Approved mockup at `ai-docs/assets/mockups/261216/harness-badge-shading/index.html` (`S0`–`S7` style definitions and default `S7` Matte Satin look).
- **Compatibility tier: T0 (transparent):** Pure frontend CSS/JS and `localStorage` UI preference; no MCP tool, `/mcp` hello, backend config schema, or store format changes.

## Constraints

- Follow matching manuals from `AGENTS.md`: `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`, and `ai-docs/manuals/testing.md`.
- Keep badge shading purely CSS-driven via `data-hb-style` rules/variables without altering badge DOM structure or badge-rendering JS.
- Apply the saved `localStorage` preset early on page bootstrap (before first paint where possible, mirroring theme bootstrap in `dashboard.js:750-767`) so `S7` or the user's chosen preset does not flash `S0` on load.
- Keep `S0` visually faithful to the existing flat look for users who prefer flat badges, and ensure text contrast remains legible across both dark and light themes and custom `--hb-bg`/`--hb-fg` bundle colors.
- Add localized labels/descriptions for the selector and all 8 presets (`S0`–`S7`) in every locale table under `agents-plugin-tool/internal/wsi18n/tables/*.json` (matching existing Appearance patterns such as `ko.json:4060-4064,4569-4576`).
- Do not modify `dashboard-config-manifest.json` or `config_registry.go` (client `localStorage` only per `(5397)=a`).

## Phases

### Phase 1: Add Appearance-tab `S0`–`S7` harness badge shading selector (default `S7`) and CSS preset rules

- Port the approved `S0`–`S7` shading CSS rules/variables from `ai-docs/assets/mockups/261216/harness-badge-shading/index.html` into:
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.css` (`.hb` built-in + `[data-hb-bg]` custom badges)
  - `agents-plugin-tool/internal/wsdashboard/assets/usage.css` (`.up-hb`)
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css` (`.hud-emblem`, as needed for shading depth)
  scoped cleanly by `[data-hb-style="s0"]`…`[data-hb-style="s7"]` with `s7` as the default fallback when unset.
- Add the preset selector UI (with inline mini badge preview per option) to the Settings → Appearance tab (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-appearance.js` and `dashboard-settings-appearance.css`), persisting to `localStorage` with fallback normalization to `s7`.
- Wire immediate cross-frame propagation between the Settings iframe and the main dashboard shell (`dashboard-settings.js`, `dashboard-shell-bridge.js`, `dashboard.js`), plus early bootstrap application on page load.
- Add i18n strings for the Appearance section and `S0`–`S7` preset names/descriptions across `agents-plugin-tool/internal/wsi18n/tables/*.json`.
- **Verification:**
  - Add unit/browser checks verifying: default/invalid `localStorage` resolves to `s7`; switching presets in Appearance updates `localStorage`, root `data-hb-style`, and the parent dashboard live across the iframe bridge; `S0` preserves flat appearance.
  - Perform a side-by-side visual capture comparison of the live dashboard badges (default `S7` plus sampled presets across rail, usage, and HUD, dark/light themes, built-in + custom colors) against `ai-docs/assets/mockups/261216/harness-badge-shading/index.html`.
