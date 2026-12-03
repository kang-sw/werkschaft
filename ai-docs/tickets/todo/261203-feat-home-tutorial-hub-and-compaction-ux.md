---
title: 홈 튜토리얼 허브 7장 통합·언어 자동시드 및 컴팩션 단일 위젯/정합성
---

# Home Tutorial Hub (7 Chapters), One-Time Language Auto-Seed, and Unified Compaction Widget & Nudge Alignment

## Background

The Werkschaft dashboard home onboarding view (`.wob`) currently presents a brief initial setup flow while advanced workflow settings (playbook tier routing, compaction thresholds, worktree hygiene, and review/Sage quality gates) live scattered across `/settings` as raw text inputs with no conceptual guidance. In addition, `workflow.lang` is not seeded from the browser locale on first visit, compaction threshold defaults differ across lead/worker percentages (`60%|180k` / `80%|230k` vs `50%|200k` / `80%|500k`), `/settings` exposes compaction thresholds as bare text fields with no live context-window feedback, and lead soft compaction nudges (`stageCompactionNudge`) calculate their displayed percentage against the native context window while the dashboard HUD computes percentage against the hard compaction threshold.

This ticket upgrades `.wob` into a 7-chapter interactive Tutorial Hub backed by live settings controls, adds one-time browser language auto-seeding, unifies compaction threshold defaults and UI around a single shared widget mounted in both Ch. 5 and `/settings`, enforces clean numeric input UX across all guide/compaction controls, and aligns the lead soft compaction nudge percentage denominator with the dashboard HUD.

Visual reference (approved v5.1 mockup, commit `8dfbe2e5`):
- `ai-docs/assets/mockups/261203/home-guide-release-notes/index.html` (with sibling `styles.css`, `app.js`)

## Decisions

- **(01)=a — Expand `.wob` into a 7-chapter interactive Tutorial Hub with 100% single-source `WsSettingsTierRouting` reuse (T0):**
  - Consolidate home onboarding into 7 continuous chapters split into `기본` (Ch. 1–3) and `심화` (Ch. 4–7) with live settings writes and conceptual workflow explanations.
  - Reuse the existing `/settings` `.tr-card` playbook tier-routing component (`WsSettingsTierRouting.mount(host, opts)`) directly inside Ch. 4 via shared/lazy asset loading, i18n keep-list, and `@container` responsive queries so onboarding and `/settings` never diverge.
  - Rejected: duplicating tier-routing HTML/JS inside onboarding assets or keeping `.wob` as a static read-only guide.
- **(16)=a — One-time browser language auto-seed for `workflow.lang` (T0):**
  - Add global-scoped boolean config key `dashboard.lang_seeded` (default `false`), declared in `agents-plugin-wsflow/dashboard-config-manifest.json` and mirrored across the settings catalog and i18n tables per `ai-docs/manuals/config-settings-ui.md`.
  - On first home/onboarding load when `dashboard.lang_seeded` is `false` and `workflow.lang` is empty, match `navigator.languages` / `navigator.language` to the supported dashboard locales, persist `workflow.lang`, and set `dashboard.lang_seeded=true`. Never overwrite an existing `workflow.lang` or re-seed after `dashboard.lang_seeded=true`.
  - Display the 11 supported dashboard languages in their native autonyms, with `Intl.DisplayNames` fallback for any non-bundled locale code.
  - Compatibility (T0): additive boolean config key; older binaries ignore unknown config keys without failing or losing data (`ai-docs/manuals/release-compatibility.md`).
  - Rejected: seeding on every visit without a marker key, or overwriting user-configured `workflow.lang`.
- **(32)=a — Unify compaction threshold UI & defaults to `70%|<m>k` / `85%|<m>k` while keeping parser compatibility (T0):**
  - The shared compaction UI widget and Go builtin defaults emit `70%|<m>k` (advisory/soft) and `85%|<m>k` (hard) exclusively.
  - Keep `wsconfig.ParseThreshold` and `/lead-tune` fully backward-compatible with legacy `N%`, `mK`, and custom-percentage `N%|mK` values.
  - Compatibility (T0): `wsconfig/compaction.go` already parses `N%|mK` in existing versions; no wire or store schema breaks.
  - Rejected: restricting the parser to 70%/85% only or introducing a new threshold grammar.
- **(33)=b — Unified 70%/85% safety-cap ratios, raised builtin defaults, and single-source compaction widget shared between Ch. 5 and `/settings` (T0):**
  - Update builtin defaults in `internal/wsconfig/compaction.go`:
    - `compaction.lead_advisory`: `70%|180k` (was `60%|180k`)
    - `compaction.lead_hard`: `85%|250k` (was `80%|230k`)
    - `compaction.worker_advisory`: `70%|200k` (was `50%|200k`)
    - `compaction.worker_hard`: `85%|500k` (was `80%|500k`)
  - Build one reusable compaction threshold widget (direct K sliders + numeric inputs for soft/hard per role, fixed 70%/85% safety-cap indicator, live 1M-context preview showing effective trigger tokens) and mount it identically in both Home Tutorial Hub Ch. 5 and the `/settings` compaction section (replacing the 4 legacy plain text threshold inputs in `dashboard-settings-rows.js`).
  - Rejected: retaining divergent 60%/50% advisory percentages, or keeping plain text inputs in `/settings` while shipping a slider/K widget only in Home Ch. 5.
- **(34)=a — Align lead soft compaction nudge percentage basis to the hard compaction threshold (T0):**
  - Update `stageCompactionNudge` in `agents-plugin-tool/internal/wsagent/compaction.go` so the displayed usage and advisory percentages divide by `denom := hard` when a hard compaction point resolves (`hard > 0`), falling back to the native context window only when no hard point resolves — matching the dashboard HUD calculation in `agents-plugin-tool/internal/wsdashboard/pageview_band.go`.
  - Compatibility (T0): prompt text alignment only; no tool schema or on-disk format change.
  - Rejected: keeping the native-window denominator in lead soft nudges while the HUD displays hard-point percentages.
- **(35)=ok — Approved v5.1 UI geometry, chapter structure, numeric input UX, and copy hygiene:**
  - Card geometry: below the WERKSCHAFT CI header, vertical span `calc(100dvh - <CI-height> - 80px)` with internal scrollable body and pinned footer; horizontal `max-width: 1280px` reserving the collapsible right-hand Release Notes side slot (populated by `261203-feat-multilingual-release-notes-and-055-onboarding-docs`) so `.tr-card` gets full width when collapsed.
  - Preserve existing live onboarding integrations verbatim where settled: Ch. 1 Harness + Basic Agent Tiers drawer (`dashboard-onboarding-harness.js` + `dashboard-onboarding-tiers.js`, core `agents.tier` `small..xlarge`), and Ch. 3 Companion `'직접 가져온 .vrm'` card, `'내 .vrm 적용'` upload button, and `'VRoid Hub ↗'` / `'VRoid Studio ↗'` guidance copy.
  - Keep Ch. 4 strictly scoped to `agent.tier_routing` without duplicating `agents.tier`.
  - Numeric input UX across Ch. 5–7 and the shared `/settings` compaction widget: `type="text" inputmode="numeric" autocomplete="off" spellcheck="false"` (no browser spinner arrows), auto-select full number on `focus`/single-click (with one-shot `mouseup` guard), zero mid-keystroke clamping during `input`, clamp bounds and enforce `soft < hard` only on `blur`/`Enter`, and revert to last committed value on `Escape`.
  - Copy hygiene: omit developer/backward-compatibility disclaimers (e.g., `/lead-tune` legacy notes or internal storage-format clauses) from user-facing UI text; never display raw `/settings?section=...` URLs in visible link labels (use localized text such as `설정에서 상세 보기` / `View details in Settings` with the section route only in `href`/`data-href`).

## Constraints

- **Implementation Conventions manuals to read before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (all shipped UI/config copy must stay downstream-first)
  - `ai-docs/manuals/wsflow-mirroring.md` (manifest changes under `agents-plugin-wsflow/`)
  - `ai-docs/manuals/ws-mcp.md` (`internal/mcp/` config registry & validation)
  - `ai-docs/manuals/release-compatibility.md` (T0 verification for every touched cross-version surface)
  - `ai-docs/manuals/performance.md` (no unnecessary disk I/O or per-render reloads)
  - `ai-docs/manuals/testing.md` (deterministic event-driven Go tests)
  - `ai-docs/manuals/config-settings-ui.md` (maintain `config_registry.go`, `dashboard-config-manifest.json`, settings catalog, and i18n tables in lockstep)
  - `ai-docs/manuals/dashboard-style.md` (Werkschaft borderless Material tonal surface system, dark-theme CSS tokens)
  - `ai-docs/manuals/frontend-typescript.md` (if authoring/editing modules under `agents-plugin-tool/frontend/` or generated assets)
- **Settings scope accuracy:** Chapter 6 (`worktree_pool`, `worktree.nudge_stale_days`, `worktree.nudge_preserved_gb`, `worktree.profile.*`) and Chapter 7 (`review.watermark_mode`, `review.watermark_merges`, `review.watermark_lines`, `review_phase`, `sage_review`, `sage_review_design`, `ticket_review_auto_ack`) keys are **project-scoped** (not global), and `sage_review_design` is **opt-in / default `off`** while `sage_review` (completeness) defaults to `auto`. Do not invent keys (`review.watermark_policy`, `tickets.sage_review`, `worktree.pool_profile`, `merge.size_guard`) or non-existent enum values (`always`).
- **Settings IA boundary:** Mount the shared compaction threshold widget into the current `/settings` compaction section; full `/settings` 5-group/15-section IA reorganization is out of scope here and handled in a separate ticket, which will reuse this widget cleanly.
- **Release Notes boundary:** This ticket provides the shell geometry and collapsible right-side slot hook for the Home Tutorial Hub; embedded 11-language release-notes content, UI population, `ai-docs/ship/ws.md`, and 0.55 external docs are out of scope here and live in `261203-feat-multilingual-release-notes-and-055-onboarding-docs`.
- **Verification environment:** Per project notes, run Go tests and Playwright browser suites on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run` (avoid local `go test` due to Windows V3 overhead).

## Prior Art

- Existing onboarding modules: search `dashboard-onboarding` under `agents-plugin-tool/internal/wsdashboard/assets/`.
- Existing tier-routing component: search `WsSettingsTierRouting` / `.tr-card` under `agents-plugin-tool/internal/wsdashboard/assets/`.
- Existing `/settings` row renderers and catalog: search `dashboard-settings-rows` and `dashboard-settings-catalog.json` under `agents-plugin-tool/internal/wsdashboard/assets/`.
- Compaction threshold defaults, parser, and lead nudge: search `CompactionDefaults` / `ParseThreshold` in `agents-plugin-tool/internal/wsconfig/` and `stageCompactionNudge` in `agents-plugin-tool/internal/wsagent/`.
- Dashboard HUD hard-point denominator reference: search `pageview_band.go` under `agents-plugin-tool/internal/wsdashboard/`.

## Phases

### Phase 1: Implement 7-Chapter Home Tutorial Hub, One-Time Language Auto-Seed, Unified Compaction Widget & Defaults, and Lead Nudge Alignment

Deliver the full end-to-end backend + frontend implementation as one coherent slice:

1. **Compaction defaults & lead soft nudge percentage alignment (Go):**
   - Update `CompactionDefaults` in `internal/wsconfig/compaction.go` to Lead `70%|180k` / `85%|250k` and Worker `70%|200k` / `85%|500k`, keeping `ParseThreshold` and legacy `N%`/`mK`/custom-`%` parsing intact. Update any tests asserting the prior defaults.
   - Update `stageCompactionNudge` in `internal/wsagent/compaction.go` so soft nudge usage and advisory percentages use the resolved hard compaction point (`hard > 0`) as denominator, falling back to native context window only when no hard point resolves (matching `pageview_band.go`). Add unit tests verifying both resolved-hard-point and native-window-fallback cases.
2. **One-time browser language auto-seed (`dashboard.lang_seeded`, Go + Frontend):**
   - Register `dashboard.lang_seeded` (boolean, default `false`, global scope) in `agents-plugin-wsflow/dashboard-config-manifest.json`, Go config registry/catalog, and all `wsi18n` locale tables per `config-settings-ui.md` (keep hidden or cleanly categorized per manifest parity tests).
   - In the Home Tutorial Hub bootstrap, when `dashboard.lang_seeded` is `false` and `workflow.lang` is empty, match browser locale against the 11 supported dashboard locales, save `workflow.lang`, and mark `dashboard.lang_seeded=true`. Render the language picker with all 11 native autonyms plus `Intl.DisplayNames` fallback.
3. **Single-source shared compaction threshold widget (`.cmp-widget`, Frontend):**
   - Extract a reusable module mounted by both Home Tutorial Hub Ch. 5 and the `/settings` compaction section (replacing the 4 bare `threshold` text inputs in `dashboard-settings-rows.js`).
   - Support Lead and Worker soft/hard direct K adjustment (sliders + numeric inputs), fixed `70% / 85%` safety-cap indicator, live 1M-context effective trigger preview, and clean persistence as `70%|<m>k` / `85%|<m>k` (gracefully displaying any legacy custom `%` value read from config without crashing).
   - Implement a shared free-typing numeric input helper used across the compaction widget and Ch. 6–7 numeric controls: `type="text" inputmode="numeric" autocomplete="off" spellcheck="false"`, CSS spinner suppression, full auto-select on `focus`/click (with one-shot `mouseup` guard), zero mid-keystroke clamping on `input`, clamp + `soft < hard` enforcement only on `blur`/`Enter`, and `Escape` revert.
4. **7-chapter Home Tutorial Hub (`.wob`, Frontend + CSS + i18n):**
   - Upgrade `.wob` to the approved v5.1 layout (`calc(100dvh - <CI-height> - 80px)`, internal scroll, pinned footer, `max-width: 1280px` with collapsible right-side slot ready for Release Notes) and 7 continuous chapters (`기본 1–3` -> `심화 4–7`):
     - Ch. 1: Harness & Basic Agent Tiers (preserve existing `dashboard-onboarding-harness.js` + `dashboard-onboarding-tiers.js` integrated drawer and core `agents.tier` `small..xlarge`).
     - Ch. 2: Workflow & Whiteboard (`workflow.lang`, `workflow.prefer_subagent` `on|off`, `workflow.whiteboard_enabled`, conceptual overview).
     - Ch. 3: Companion & Tour (preserve existing `.vrm` card, `'내 .vrm 적용'` upload button, and `'VRoid Hub ↗'` / `'VRoid Studio ↗'` guidance verbatim).
     - Ch. 4: Playbook Tier Routing (mount `WsSettingsTierRouting.mount(host, opts)` single-source `.tr-card` with `@container` responsiveness; no `agents.tier` duplication).
     - Ch. 5: Compaction & Context Management (`compaction.lead_mode`, `compaction.worker_mode`, `compaction.summary_mode`, shared `.cmp-widget`).
     - Ch. 6: Worktree Management (project-scoped `worktree_pool`, `worktree.nudge_stale_days`, `worktree.nudge_preserved_gb`, `worktree.profile.*` overview, isolation/parallel concepts).
     - Ch. 7: Review & Quality Gates (project-scoped `review.watermark_mode`, `review.watermark_merges`, `review.watermark_lines`, `review_phase`, `sage_review`, `sage_review_design` opt-in default `off`, `ticket_review_auto_ack`, conceptual overview).
   - Ensure zero raw `/settings?section=...` URLs in visible UI link text and zero developer/backward-compatibility disclaimers in user-facing copy. Provide localized strings across all 11 dashboard languages in `internal/wsi18n/tables/`.

**Verification expectations:**
- Go test suites on `w5090`: `wsconfig` compaction defaults & legacy parser compatibility, `wsagent` `stageCompactionNudge` hard-point vs native-window denominator unit tests, `config_manifest_parity` / catalog / i18n parity tests (`dashboard.lang_seeded` + all 11 locales).
- Browser/Playwright tests on `w5090`:
  - All 7 chapters navigate cleanly, Ch. 1 preserves Harness+Tiers drawer, Ch. 3 preserves `.vrm` upload & VRoid links, Ch. 4 mounts single-source `WsSettingsTierRouting` `.tr-card` without `agents.tier` duplication.
  - Shared compaction widget renders identically in Ch. 5 and `/settings` compaction section, saves `70%|<m>k` / `85%|<m>k`, and updates live 1M preview.
  - Numeric input UX verified on Ch. 5–7 and `/settings`: zero `type="number"`, focus/click selects full text, typing `"1"` -> `"18"` -> `"180"` is not clamped mid-keystroke, `Enter`/`blur` clamps bounds and `soft < hard`, `Escape` reverts.
  - One-time `workflow.lang` auto-seed sets `dashboard.lang_seeded=true` once and never overwrites an explicit `workflow.lang`.
  - Side-by-side visual capture comparison (wide desktop and narrow viewport) against `ai-docs/assets/mockups/261203/home-guide-release-notes/index.html` (commit `8dfbe2e5`).
