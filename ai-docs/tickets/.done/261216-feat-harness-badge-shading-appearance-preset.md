---
title: 외관 탭 하네스 뱃지 셰이딩 프리셋 선택기(S0~S7, 기본값 S7) 도입
related:
  261216-bug-approval-spinner-binary-blink-transition: Shares the badge mockup and owns its motion correction
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: a29eac976466c739
sage-review-completeness-reviewed: a29eac976466c739
completed: 2026-12-17
---

# Appearance-Tab Harness Badge Shading Preset Selector (`S0`–`S7`, Default `S7`)

## Background

Werkschaft Dashboard renders harness badges (`.hb`, `.up-hb`, `.hud-emblem`) with flat single-tone fills across the session rail, usage panels, and composer HUD (`agents-plugin-tool/internal/wsdashboard/assets/dashboard.css:218-247`, `usage.css:144-152`, `dashboard-composer.css:117-122`). An approved interactive visual mockup (`ai-docs/assets/mockups/261216/harness-badge-shading/index.html`) explored 8 shading styles (`S0` flat through `S7` matte satin) across square, rectangular, and text badges for both built-in and custom bundle harnesses. Because all 8 styles can be expressed purely through root attribute + CSS variables/rules (`data-hb-style="s0"`…`"s7"`), exposing them as a lightweight Appearance-tab selector with `S7` as the default gives users immediate texture customization without changing badge-rendering JavaScript or backend config schemas.

## Decisions

- **(5381) Apply shading uniformly to both custom bundle badges and the 5 built-in harnesses:** Confirmed by Owner (`(5381)=a`; approval provenance: commit `3771dfc3d8`, `## AI Context`). Apply the active shading preset across `.hb` (including `[data-hb-bg]` custom badges and default `werk`/`pi-rpc`/`claude`/`codex`/`agy`; live Pi uses `pi-rpc`, while `pi` is archived history only: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.css#L228-L233`), `.up-hb`, and `.hud-emblem` so rail, usage, and HUD badges maintain consistent material depth. *Rejected:* applying shading only to custom bundle badges while leaving default harnesses flat.
- **(5397) Browser `localStorage` Appearance-tab selector exposing all 8 presets (`S0`–`S7`), defaulting to `S7`:** Confirmed by Owner (`(5397)=a`, superseding `(5380)`; approval provenance: commit `3771dfc3d8`, `## AI Context`). Store the selected preset in browser `localStorage` (matching existing Appearance-tab `ws_dashboard_fonts` and `ws.userAlert.soundEnabled` preferences in `dashboard-settings-appearance.js:335-350,937-959`), normalize missing or invalid values to `s7`, apply it as `data-hb-style="s0"..."s7"` on the document root (modeled after the messenger popup-scoped preset attribute pattern in `dashboard-settings-appearance-messenger.js:571-576`, `dashboard-companion-messenger-themes.css:2-13`), and broadcast updates across the settings iframe ↔ dashboard bridge (`dashboard-settings.js:321-338`, `dashboard-shell-bridge.js:239-242`, `dashboard.js`) for immediate live preview. *Rejected:* server-backed `wsconfig` (`dashboard-config-manifest.json`) storage; exposing only a 4-preset subset instead of all 8 `S0`–`S7` presets.
- **Visual reference:** Approved mockup at `ai-docs/assets/mockups/261216/harness-badge-shading/index.html` (`S0`–`S7` style definitions at `ai-docs/assets/mockups/261216/harness-badge-shading/index.html#L109-L217`; `S7` Matte Satin is the confirmed product default; the mockup itself initializes `activeStyle: "S2"` at line 1555).
- **S0 baseline (auto-confirmed).** Preserve the existing flat fills, opacity and inset borders. Owner decision (4202) in `261214-feat-custom-bundle-per-tier-bg-redesign` and commit `8224dbab05` require harness-mode inheritance. The mockup's generic `box-shadow: none` would erase the Pi and OpenAI variant borders. Keep custom background and text overrides independent.
- **Compatibility tier: T0 (transparent):** Pure frontend CSS/JS and `localStorage` UI preference; no MCP tool, `/mcp` hello, backend config schema, or store format changes.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/mcp/config_registry.go)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/internal/wsdashboard/assets/)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)

- Follow matching manuals from `AGENTS.md`: `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-authoring.md`, `ai-docs/manuals/live-ui-workflow.md`, and `ai-docs/manuals/testing.md`.
- Keep badge shading purely CSS-driven via `data-hb-style` rules/variables without altering badge DOM structure or badge-rendering JS.
- Apply the saved `localStorage` preset early on page bootstrap (before first paint where possible; existing theme first-paint behavior instead uses a server-read cookie: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.js#L751-L767`, `agents-plugin-tool/internal/wsdashboard/theme.go#L8-L12`) so `S7` or the user's chosen preset does not flash `S0` on load.
- Keep `S0` visually faithful to the existing flat look for users who prefer flat badges, and ensure text contrast remains legible across both dark and light themes and custom `--hb-bg`/`--hb-fg` bundle colors.
- Add localized labels/descriptions for the selector and all 8 presets (`S0`–`S7`) in every locale table under `agents-plugin-tool/internal/wsi18n/tables/*.json` (matching existing Appearance patterns such as `ko.json:4060-4064,4569-4576`).
- Do not modify `dashboard-config-manifest.json` or `config_registry.go` (client `localStorage` only per `(5397)=a`).

## Prior Decisions

- 199a8eade5 (2026-12-16, commit): "docs(mockups): add harness badge shading visual mockup (S0-S7)" — bearing: supports
- 8224dbab05 (2026-12-15, commit): "Preserves native .hb[data-h] background, foreground, opacity, and inset borders when TierBadge omits Color (harness mode)" — bearing: constrains
- a9e620942d (2026-12-09, commit): "single source of truth for harness badges is the .hb[data-h] ::before label/color table in dashboard.css." — bearing: constrains
- f962646fbb (2026-12-04, commit): "Dedicated classic script dashboard-settings-appearance.js + dashboard-settings-appearance.css registered in pages.go" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Dashboard CSS, Appearance JS/CSS, shell bridge JS, and wsi18n/tables/*.json in Phase 1 |
| scope.surface | cross-module | Settings iframe and dashboard shell exchange the preference |
| scope.new_public_symbol | no | No new exported backend symbol or MCP API planned |
| scope.new_type_contract | yes | New frontend preference and settings-to-shell propagation payload; exact shape unsettled |
| scope.test_surface | existing | agents-plugin-tool/internal/wsdashboard/appearance_ui_browser_test.go; frontend-settings-appearance-messenger.test.js |
| complexity.reuse_points | confirmed | Existing Appearance localStorage preferences and theme iframe bridge |
| complexity.side_effect_risk | moderate | Root CSS affects rail, usage, HUD, and custom color overrides |
| risk.correctness | moderate | CSS precedence and early storage normalization must preserve all badge variants |
| risk.fit | moderate | Eight preset previews must fit Appearance and preserve dark/light contrast |
| risk.test | moderate | Cross-frame live preview and first-paint behavior need browser verification |
| risk.security_or_contract | moderate | New bridge payload requires same-origin and source validation like existing theme messages |

## Phases

### Phase 1: Add Appearance-tab `S0`–`S7` harness badge shading selector (default `S7`) and CSS preset rules

- Keep the existing `.hb::before` glyphs, status overlays and running/permission indicators intact. HUD emblems share the `.hb` color rules (`dashboard-composer.css:117-120`). Usage badges use `data-k` (`usage.js:657-660`). Apply the presets to existing carriers without adding new badge data. The related spinner ticket only changes motion in the shared mockup, so neither ticket requires the other to land first.
- Port the approved `S0`–`S7` shading CSS rules/variables from `ai-docs/assets/mockups/261216/harness-badge-shading/index.html` into:
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard.css` (`.hb` built-in + `[data-hb-bg]` custom badges)
  - `agents-plugin-tool/internal/wsdashboard/assets/usage.css` (`.up-hb`)
  - `agents-plugin-tool/internal/wsdashboard/assets/dashboard-composer.css` (`.hud-emblem`, as needed for shading depth)
  scoped cleanly by `[data-hb-style="s0"]`…`[data-hb-style="s7"]` with `s7` as the default fallback when unset.
- Add the preset selector UI (with inline mini badge preview per option) to the Settings → Appearance tab (`agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-appearance.js` and `dashboard-settings-appearance.css`), persisting to `localStorage` with fallback normalization to `s7`.
- Wire immediate cross-frame propagation between the Settings iframe and the main dashboard shell (`dashboard-settings.js`, `dashboard-shell-bridge.js`, `dashboard.js`), plus early bootstrap application on page load.
- Add i18n strings for the Appearance section and `S0`–`S7` preset names/descriptions across `agents-plugin-tool/internal/wsi18n/tables/*.json`.
- **Verification:**
  - Add unit/browser checks verifying: default/invalid `localStorage` resolves to `s7`; switching presets in Appearance updates `localStorage`, root `data-hb-style`, and the parent dashboard live across the iframe bridge; `S0` matches the current flat appearance, including native Pi and `codex_openai` insets, muted archived Pi and custom colors. Check that a text-only override retains the native fill. Verify a reload, unavailable storage, and immediate updates on the shell and already mounted dashboard frames using the existing origin and source checks.
  - Perform a side-by-side visual capture comparison of the live dashboard badges (default `S7` plus sampled presets across rail, usage, and HUD, dark/light themes, built-in + custom colors) against `ai-docs/assets/mockups/261216/harness-badge-shading/index.html`. Select S7 explicitly in the mockup. Check that shading leaves running and approval indicators visible.

### Result (9617b3cb5d) - 2026-12-17

- `9617b3cb5d` added eight localized previews in all 11 languages. The shared head bootstrap reads `ws_dashboard_hb_style` before paint and defaults to S7. The validated settings bridge updates the shell, session frames and compact Messenger even when browser storage is denied. In that case the selection lasts only for the current dashboard. Compatibility remains T0. The base ignores the key and reopening the new build restores a saved value (`dashboard.tmpl:28–45`).
- The HUD already uses `.hb`, so it shares the rail rules. Usage badges retain their `data-k` colors. Separate fill, ink and edge variables preserve flat S0, Pi and OpenAI insets, archived opacity and independent bundle text and color overrides. Badge markup and renderers stayed unchanged.
- `cf7b49b8f6` repaired the two Important findings. HB-1 loads the real bootstrap in both Messenger fixtures. HB-2 waits for the preview to replace the outgoing inspector before checking the rendered badge label.

**Verification**

- The frontend build and package asset check passed with one existing size warning for `remote-chat.mjs` (1.1 MB). `npm run --prefix frontend verify` passed type checking, contracts and test groups (4,454/4,457, 2,320/2,323, 56/56 and 1/1, six skips). Focused Go checks passed for badge and frame contracts, locale parity, `TestJSTestwaitRatchet`, `TestTestwaitRatchet` and `TestWindowsTestStaticGuards`.
- Chromium passed `TestAppearanceBadgeStyleBrowser` with storage available and denied, `TestBundleBadgeSurfacesBrowser` and `TestTierRoutingBadgesBrowser`. After the repair, both consecutive tier-routing runs passed with screenshots disabled and the two Messenger suites passed 13/13. The JS wait ratchet and `git diff --check` passed again.
- Compared `/private/tmp/ws-badge-AfwL1B/comparison.png` side by side with `ai-docs/assets/mockups/261216/harness-badge-shading/index.html`. S7 (explicitly selected), S0, S3 and S6 matched in light and dark themes across rail, usage and HUD samples, including built-in and custom colors. All 72 gradient comparisons matched. Running and approval indicators remained visible.
- Independent full review covered correctness, fit, tests and performance over `b41d48036ce2ca79da4ce4dd28a8084649db1b6c..cf7b49b8f6fa039b5625cee768cb6f803cf41e4b`. R1 (`4e9b5bb4-01-findings.md`) and R2 (`8494a076-01-findings.md`) are under `/Users/kang-sw/.cache/ws@kang-sw-devenv/proj/17da6bdc@c0670dfb/review-paths/`. R2 cleared HB-1 and HB-2 with no open Critical or Important findings. It verified 13/13 Messenger tests, 117/117 Messenger and composer checks, three consecutive Chromium tier-routing runs and the JS wait ratchet.

**Deferred items**

- The lead deferred Minor HB-3, aligning the preference key label at `dashboard-settings-appearance.js:969` with adjacent Appearance controls.
- Three unrelated assertions in `frontend-settings.test.js:130,183,1648` also failed on the base revision. Their expected lists omit the Messenger theme, deprecated `compaction.summary_mode` and two tier-routing badge rows respectively. The lead accepted these as outside scope.
