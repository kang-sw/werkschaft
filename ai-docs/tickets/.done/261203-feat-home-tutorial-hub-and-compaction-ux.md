---
title: 홈 튜토리얼 허브 7장 통합·언어 자동시드 및 컴팩션 단일 위젯/정합성
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 663f19347d4f0775
sage-review-completeness-reviewed: 663f19347d4f0775
completed: 2026-12-03
---

# Home Tutorial Hub (7 Chapters), One-Time Language Auto-Seed, and Unified Compaction Widget & Nudge Alignment

## Background

The Werkschaft dashboard home onboarding view (`.wob`) currently presents a brief initial setup flow while advanced workflow settings (playbook tier routing, compaction thresholds, worktree hygiene, and review/Sage quality gates) live across `/settings` with dedicated tier-routing UI and plain-text compaction threshold controls (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js#L53-L78; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-rows.js#L484-L484). In addition, `workflow.lang` is not seeded from the browser locale on first visit, compaction threshold defaults differ across lead/worker percentages (`60%|180k` / `80%|230k` vs `50%|200k` / `80%|500k`), `/settings` exposes compaction thresholds as bare text fields with no live context-window feedback, and lead soft compaction nudges (`stageCompactionNudge`) calculate their displayed percentage against the native context window while the dashboard HUD computes percentage against the hard compaction threshold.

This ticket upgrades `.wob` into a 7-chapter interactive Tutorial Hub backed by live settings controls, adds one-time browser language auto-seeding, unifies compaction threshold defaults and UI around a single shared widget mounted in both Ch. 5 and `/settings`, enforces clean numeric input UX across all guide/compaction controls, and aligns the lead soft compaction nudge percentage denominator with the dashboard HUD.

Visual reference (approved v5.1 mockup, commit `8dfbe2e5`):
- `ai-docs/assets/mockups/261203/home-guide-release-notes/index.html` (with sibling `styles.css`, `app.js`)

## Decisions

- **(01)=a — Expand `.wob` into a 7-chapter interactive Tutorial Hub with 100% single-source `WsSettingsTierRouting` reuse (T0):**
  - Consolidate home onboarding into 7 continuous chapters split into `기본` (Ch. 1–3) and `심화` (Ch. 4–7) with live settings writes and conceptual workflow explanations.
  - Reuse the existing `/settings` `.tr-card` playbook tier-routing component (`WsSettingsTierRouting.render(ctx)`, which returns the card element (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js#L53-L78; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js#L736-L739)) directly inside Ch. 4 via shared/lazy asset loading, i18n keep-list, and `@container` responsive queries so onboarding and `/settings` never diverge.
  - Rejected: duplicating tier-routing HTML/JS inside onboarding assets or keeping `.wob` as a static read-only guide.
- **(16)=a — One-time browser language auto-seed for `workflow.lang` (T0):**
  - Add global-scoped boolean config key `dashboard.lang_seeded` (default `false`), declared in `agents-plugin-wsflow/dashboard-config-manifest.json` and mirrored across the settings catalog and i18n tables per `ai-docs/manuals/config-settings-ui.md`.
  - On first home/onboarding load when `dashboard.lang_seeded` is `false` and `workflow.lang` is empty, match `navigator.languages` / `navigator.language` to the supported dashboard locales, persist `workflow.lang`, and set `dashboard.lang_seeded=true`. Never overwrite an existing `workflow.lang` or re-seed after `dashboard.lang_seeded=true`.
  - Display the 11 supported dashboard languages in their native autonyms, with `Intl.DisplayNames` fallback for any non-bundled locale code.
  - Compatibility (T0): additive boolean scalar override stored in `Config.Overrides` (`map[string]string`). Verified against `v0.54.2`: `agents-plugin-tool/internal/wsconfig/config.go:34-40` decodes all override entries into `Overrides map[string]string`, `agents-plugin-tool/internal/wsconfig/resolver.go:337-357` (`setOverrideInFileRMW`) preserves all untouched `Overrides` entries on write, and `agents-plugin-tool/internal/wsconfig/settings_compat_test.go:10-72` tests unknown-key preservation; older binaries ignore unknown keys in `Overrides` without failing or losing data (`ai-docs/manuals/release-compatibility.md`).
  - Rejected: seeding on every visit without a marker key, or overwriting user-configured `workflow.lang`.
- **(44) [technical] Unmatched browser locale leaves `workflow.lang` unset and sets `dashboard.lang_seeded=true`:**
  - When `dashboard.lang_seeded` is `false` and `workflow.lang` is empty, if none of `navigator.languages` / `navigator.language` match the 11 bundled dashboard locales, leave `workflow.lang` unset (preserving Werkschaft's default follow-prompt-language / English fallback behavior) and still persist `dashboard.lang_seeded=true` so the first-visit check runs strictly once.
  - Rejected: forcing `workflow.lang` to `"English"` for non-bundled users (which overrides natural prompt-language matching), or leaving `dashboard.lang_seeded=false` and re-checking on every load.
- **(45) [technical] Per-key compaction widget saves preserve untouched legacy custom-`%` values:**
  - Persist each compaction threshold key individually when edited and committed in the shared widget; clamp the edited value against its sibling's K to enforce `soft < hard` rather than rewriting the untouched sibling. Untouched legacy custom-percentage values (e.g., `60%|180k` or `/lead-tune` overrides) remain untouched on disk, while any key explicitly edited and committed via the widget writes normalized `70%|<m>k` (advisory) or `80%|<m>k` (hard).
  - Rejected: bulk-saving all 4 compaction threshold keys on any edit (which would silently overwrite untouched legacy custom-percentage settings).
- **(32)=a (updated by `(33)=a`) — Unify compaction threshold UI & defaults to `70%|<m>k` / `80%|<m>k` while keeping parser compatibility (T0):**
  - The shared compaction UI widget and Go builtin defaults emit `70%|<m>k` (advisory/soft) and `80%|<m>k` (hard) exclusively.
  - Keep `wsconfig.ParseThreshold` and `/lead-tune` fully backward-compatible with legacy `N%`, `mK`, and custom-percentage `N%|mK` values.
  - Compatibility (T0): `wsconfig/compaction.go` already parses `N%|mK` in existing versions; no wire or store schema breaks.
  - Rejected: restricting the parser to 70%/80% only or introducing a new threshold grammar.
- **(33)=a (revising `(33)=b`) — Unified `70%`/`80%` safety-cap ratios, raised lead hard token cap, and single-source compaction widget shared between Ch. 5 and `/settings` (T0):**
  - Keep the hard safety-cap percentage at `80%` so `120% * 80% = 96%` stays reachable on `200k–294k` context windows and preserves all three `120%` safety backstops (`escalateHardOverflow` at `wsagent/compaction.go:1436`, `261203-fix-compaction-native-fallback-threshold-120pct`, and `261203-bug-compaction-zero-tool-runaway-guard`) with zero cross-ticket rework.
  - Update builtin defaults in `internal/wsconfig/compaction.go`:
    - `compaction.lead_advisory`: `70%|180k` (was `60%|180k`)
    - `compaction.lead_hard`: `80%|250k` (was `80%|230k`)
    - `compaction.worker_advisory`: `70%|200k` (was `50%|200k`)
    - `compaction.worker_hard`: `80%|500k` (unchanged `80%|500k`)
  - Build one reusable compaction threshold widget (direct K sliders + numeric inputs for soft/hard per role, fixed `70% / 80%` safety-cap indicator, live `200k` and `1M` context-window preview showing effective trigger tokens) and mount it in both Home Tutorial Hub Ch. 5 (`global` / `all`) and the `/settings` compaction section (replacing the 4 legacy plain text threshold inputs in `dashboard-settings-rows.js` while preserving `/settings` scope/harness/reset/provenance/proposal behavior per `(47)`).
  - Rejected: raising the hard safety cap to `85%` (makes `120% * 85% = 102%` unreachable on `< 294k` windows and silently disables the `120%` overflow/native-fallback/EMS backstops); clamping `120%` inside `wsagent`; accepting native-only compaction on `< 294k` windows; retaining divergent `60%/50%` advisory percentages; keeping plain text inputs in `/settings`.
- **(34)=a — Align soft compaction nudge percentage basis to the hard compaction threshold (T0):**
  - Update `stageCompactionNudge` in `agents-plugin-tool/internal/wsagent/compaction.go:2080-2132` (lines `:2116` and `:2120`) so the displayed usage and advisory percentages divide by `denom := hard` when a hard compaction point resolves (`hard > 0`), falling back to the native context window only when no hard point resolves — matching the dashboard HUD calculation in `agents-plugin-tool/internal/wsdashboard/pageview_band.go`. This applies to both leads and non-mid-turn-steer workers handled by `stageCompactionNudge`; update `compaction_advisory_test.go` assertions accordingly.
  - Compatibility (T0): prompt text alignment only; no tool schema or on-disk format change.
  - Rejected: keeping the native-window denominator in soft nudges while the HUD displays hard-point percentages.
- **(35)=ok — Approved v5.1 UI geometry, chapter structure, numeric input UX, and copy hygiene:**
  - Card geometry: below the WERKSCHAFT CI header, vertical span `calc(100dvh - <CI-height> - 80px)` with internal scrollable body and pinned footer; horizontal `max-width: 1280px` reserving the collapsible right-hand Release Notes side slot (populated by `261203-feat-multilingual-release-notes-and-055-onboarding-docs`) so `.tr-card` gets full width when collapsed.
  - Preserve existing live onboarding integrations verbatim where settled: Ch. 1 Harness + Basic Agent Tiers drawer (`dashboard-onboarding-harness.js` + `dashboard-onboarding-tiers.js`, core `agents.tier` `small..xlarge`), and Ch. 3 Companion `'직접 가져온 .vrm'` card, `'내 .vrm 적용'` upload button, and `'VRoid Hub ↗'` / `'VRoid Studio ↗'` guidance copy.
  - Keep Ch. 4 strictly scoped to `agent.tier_routing` without duplicating `agents.tier`.
  - Numeric input UX across Ch. 5–7 and the shared `/settings` compaction widget: `type="text" inputmode="numeric" autocomplete="off" spellcheck="false"` (no browser spinner arrows), auto-select full number on `focus`/single-click (with one-shot `mouseup` guard), zero mid-keystroke clamping during `input`, clamp bounds and enforce `soft < hard` only on `blur`/`Enter`, and revert to last committed value on `Escape`.
  - Copy hygiene: omit developer/backward-compatibility disclaimers (e.g., `/lead-tune` legacy notes or internal storage-format clauses) from user-facing UI text; never display raw `/settings?section=...` URLs in visible link labels (use localized text such as `설정에서 상세 보기` / `View details in Settings` with the section route only in `href`/`data-href`).
- **(46)=a — Keep `workflow.lang` (agent conversation language) and `ws_dashboard_lang` (dashboard UI + Release Notes language) independent:**
  - Home Tutorial Hub Ch. 2 edits `workflow.lang` only and never mutates the `ws_dashboard_lang` display cookie. Dashboard UI chrome and Release Notes (`261203-feat-multilingual-release-notes-and-055-onboarding-docs`) follow `ws_dashboard_lang` / `Accept-Language` independently.
  - Rejected: coupling Ch. 2 `workflow.lang` writes to `ws_dashboard_lang`, or making Release Notes override `ws_dashboard_lang` with `workflow.lang`.
- **(47) [announced] Preserve `/settings` per-key scope, per-harness, reset, provenance, and proposal behavior for the four compaction threshold keys:**
  - Because `compaction.lead_advisory`, `compaction.lead_hard`, `compaction.worker_advisory`, and `compaction.worker_hard` declare `selectors: ["harness"]` (`dashboard-settings-catalog.json:42-45`) and `/settings` supports scope switching, per-harness overrides, per-key reset-to-inherit, provenance drawers, and repo-proposal drafts (`dashboard-settings-rows.js:554-606,621-694`), mounting the shared compaction widget in `/settings` must preserve those capabilities (binding to the active `/settings` scope, selected harness, per-key reset/provenance, and proposal flow). Home Tutorial Hub Ch. 5 mounts the same widget bound to `global` scope and the all-harness (`all`) entry.
  - Rejected: dropping per-harness overrides, reset-to-inherit, provenance, or scope/proposal controls from `/settings` by mounting a global-only widget there.
- **(48) [technical] Bind 11-language matching/autonyms to live `wsi18n.Languages()` and gate auto-seed on empty resolved `workflow.lang`:**
  - Source the 11-language picker options, native autonyms (`lang.name`), and browser-locale matching from live `wsi18n.Languages()` (`de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant`, superseding the mockup's stale Vietnamese / single-Chinese sample entries during visual comparison). Persist the matched locale's native autonym (`lang.name`, e.g., `"한국어"`, matching the approved mockup) when auto-seeding or picking from the list, while gracefully displaying and preserving any existing free-form value (e.g., `"Korean"`, `"ko"`). Gate one-time auto-seeding on an empty **resolved** `workflow.lang` (not global-only) so a project/repo-configured `workflow.lang` is never shadowed.
  - Rejected: hardcoding the mockup's sample language list instead of `wsi18n.Languages()`, or checking global-only `workflow.lang` (which could write a redundant global override when project/repo already configures `workflow.lang`).

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/ws-mcp.md (declared for agents-plugin-tool/internal/mcp/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/config-settings-ui.md (declared for agents-plugin-tool/internal/mcp/config_registry.go, agents-plugin-wsflow/config-manifest.json, agents-plugin-wsflow/agy-config-manifest.json, agents-plugin-wsflow/dashboard-config-manifest.json, agents-plugin-tool/internal/wsdashboard/config_routes.go, agents-plugin-tool/internal/wsdashboard/config_proposals.go, agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings*)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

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
- **Settings IA boundary:** This ticket owns replacing the 4 bare compaction threshold inputs in the current `/settings` compaction section with the shared widget while preserving per-key scope, per-harness (`selectors: ["harness"]`), reset-to-inherit, provenance, and repo-proposal behavior plus sibling compaction rows added by ready tickets (`compaction.native_fallback_percent` from `261203-fix-compaction-native-fallback-threshold-120pct`, `compaction.idle_nudge_tokens` / `compaction.idle_nudge_seconds` from `261203-feat-idle-compaction-nudge`); full `/settings` 5-group/15-section IA reorganization is out of scope here (downstream IA work can relocate/host the already-mounted shared widget rather than duplicating replacement).
- **Release Notes boundary & slot contract:** This ticket provides the shell geometry and an empty right-hand DOM slot hook in `.wob` that stays hidden/collapsed (giving the hub full `1280px` width) until populated; `261203-feat-multilingual-release-notes-and-055-onboarding-docs` owns mounting the Release Notes side card, collapse toggle (`localStorage`), narrow-viewport badge/popup, embedded 11-language content, `ai-docs/ship/ws.md`, and 0.55 external docs.
- **Coordination with ready compaction siblings:** Coordinate default-dependent test fixtures with `261203-fix-compaction-native-fallback-threshold-120pct` and `261203-feat-idle-compaction-nudge` depending on merge order.
- **Verification environment:** Per project notes, run Go tests and Playwright browser suites on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run` (avoid local `go test` due to Windows V3 overhead).

## Prior Art

- Existing onboarding modules: search `dashboard-onboarding` under `agents-plugin-tool/internal/wsdashboard/assets/`.
- Existing tier-routing component: search `WsSettingsTierRouting` / `.tr-card` under `agents-plugin-tool/internal/wsdashboard/assets/`.
- Existing `/settings` row renderers and catalog: search `dashboard-settings-rows` and `dashboard-settings-catalog.json` under `agents-plugin-tool/internal/wsdashboard/assets/`.
- Compaction threshold defaults, parser, and lead nudge: search `CompactionDefaults` / `ParseThreshold` in `agents-plugin-tool/internal/wsconfig/` and `stageCompactionNudge` in `agents-plugin-tool/internal/wsagent/`.
- Dashboard HUD hard-point denominator reference: search `pageview_band.go` under `agents-plugin-tool/internal/wsdashboard/`.

## Prior Decisions

- 8dfbe2e59 (2026-12-03, commit): "replaces type=number with text/inputmode=numeric (no spinners), auto-selects on focus/click, removes mid-typing min-clamp bug" — bearing: supports
- 76e369311 (2026-12-03, commit): "Restructures TOC into 7 continuous chapters (기본 1-3 -> 심화 4-7)" — bearing: supports
- c6fd8ae17 (2026-12-03, commit): "preserve existing integrated Harness + Basic Agent Tiers drawer UX" — bearing: constrains
- ef354da56 (2026-12-03, commit): "Owner spotted that Chapter 3 (컴패니언 & 둘러보기) of the Home Guide v4 mockup omitted the existing live onboarding '직접 가져온 .vrm' upload card and VRoid Hub / VRoid Studio discovery links." — bearing: constrains
- 181304309 (2026-12-03, commit): "Owner requested replacing raw /settings?section=... URLs in visible UI link copy on p11 with understated localized text ('설정에서 상세 보기'), retaining deep-link routes only in data-href." — bearing: constrains
- 759f5309d (2026-12-01, commit): "Keep self-summary as the default so existing compaction behavior and cost remain unchanged until the owner selects pooled mode." — bearing: constrains
- 261124-feat-ws-managed-compaction (2026-11-25, commit): "direct no-arg ws/compact bypasses Stage 1 steer straight to native /compact" — bearing: constrains
- 261117-feat-ws-hosted-compaction-lifecycle (2026-11-19, commit): "Harness command, lifecycle and prompt-persistence facts stay on descriptors; common code does not branch on harness names." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsconfig/compaction.go, agents-plugin-tool/internal/wsagent/compaction.go, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wsi18n/tables/, agents-plugin-wsflow/dashboard-config-manifest.json |
| scope.surface | cross-module | dashboard controls persist wsconfig values; daemon compaction behavior and MCP settings catalog also change |
| scope.new_public_symbol | yes | dashboard.lang_seeded config key |
| scope.new_type_contract | yes | global boolean dashboard.lang_seeded, default false, with one-time language-seeding semantics |
| scope.test_surface | existing | agents-plugin-tool/internal/wsconfig/compaction_test.go, agents-plugin-tool/internal/wsagent/compaction_advisory_test.go, agents-plugin-tool/internal/wsdashboard/onboarding_browser_test.go, agents-plugin-tool/internal/mcp/config_manifest_parity_test.go |
| complexity.reuse_points | confirmed | read ParseThreshold, stageCompactionNudge, pageview_band.go denominator, WsSettingsTierRouting.render, onboarding harness/tiers/VRM modules and threshold row renderer |
| complexity.side_effect_risk | high | changes builtin compaction trigger points and persists browser-selected workflow language |
| risk.correctness | high | legacy thresholds, one-time writes, unresolved hard points and soft/hard numeric invariants need coordinated handling |
| risk.fit | high | seven chapters must share existing settings components, preserve onboarding integrations and provide the sibling release-notes slot |
| risk.test | high | locale parity, browser lifecycle, shared widget persistence and denominator fallbacks span Go and browser verification |
| risk.security_or_contract | moderate | additive persisted config key and changed compaction defaults require old-reader preservation; workflow.lang affects agent instructions |

## Phases

### Phase 1: Implement 7-Chapter Home Tutorial Hub, One-Time Language Auto-Seed, Unified Compaction Widget & Defaults, and Lead Nudge Alignment

Deliver the full end-to-end backend + frontend implementation as one coherent slice:

1. **Compaction defaults & soft nudge percentage alignment (Go):**
   - Update `CompactionDefaults` in `internal/wsconfig/compaction.go` to Lead `70%|180k` / `80%|250k` and Worker `70%|200k` / `80%|500k` (keeping the hard cap at `80%` per `(33)=a` so `120% * 80% = 96%` stays reachable on `200k–294k` windows), keeping `ParseThreshold` and legacy `N%`/`mK`/custom-`%` parsing intact. Update any tests asserting the prior defaults (coordinating with `261203-fix-compaction-native-fallback-threshold-120pct` and `261203-feat-idle-compaction-nudge` if already landed).
   - Update `stageCompactionNudge` in `internal/wsagent/compaction.go:2080-2132` (`:2116` and `:2120`) so soft nudge usage and advisory percentages (for leads and non-mid-turn-steer workers handled there) use the resolved hard compaction point (`hard > 0`) as denominator, falling back to native context window only when no hard point resolves (matching `pageview_band.go`). Update `compaction_advisory_test.go` assertions and add unit tests verifying both resolved-hard-point and native-window-fallback cases.
2. **One-time browser language auto-seed (`dashboard.lang_seeded`, Go + Frontend):**
   - Register `dashboard.lang_seeded` (boolean, default `false`, global scope) in `agents-plugin-wsflow/dashboard-config-manifest.json`, Go config registry/catalog, and all `wsi18n` locale tables per `config-settings-ui.md` (keep hidden or cleanly categorized per manifest parity tests).
   - In the Home Tutorial Hub bootstrap, when `dashboard.lang_seeded` is `false` and the resolved `workflow.lang` is empty, match `navigator.languages` / `navigator.language` against live `wsi18n.Languages()` (`de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant`), save the matched locale's native autonym (`lang.name`) to `workflow.lang` when matched, and always mark `dashboard.lang_seeded=true` (leaving `workflow.lang` unset if no bundled locale matches). Render the language picker from live `wsi18n.Languages()` native autonyms plus `Intl.DisplayNames` fallback while preserving any existing free-form value; keep `workflow.lang` writes independent from `ws_dashboard_lang` per `(46)=a`.
3. **Single-source shared compaction threshold widget (`.cmp-widget`, Frontend):**
   - Extract a reusable module mounted by both Home Tutorial Hub Ch. 5 (`global` scope, `all` harness) and the `/settings` compaction section (replacing the 4 bare `threshold` text inputs in `dashboard-settings-rows.js` while preserving `/settings`'s active scope picker, per-harness selector, per-key reset-to-inherit, provenance drawers, repo-proposal drafts, and sibling compaction rows).
   - Support Lead and Worker soft/hard direct K adjustment (sliders + numeric inputs), fixed `70% / 80%` safety-cap indicator, live `200k` and `1M` context-window effective trigger preview, and per-key persistence as `70%|<m>k` / `80%|<m>k` on edit (gracefully displaying any legacy custom `%` value read from config without crashing, preserving untouched legacy keys on disk, and clamping the edited key against its sibling's K to enforce `soft < hard`).
   - Implement a shared free-typing numeric input helper used across the compaction widget and Ch. 6–7 numeric controls: `type="text" inputmode="numeric" autocomplete="off" spellcheck="false"`, CSS spinner suppression, full auto-select on `focus`/click (with one-shot `mouseup` guard), zero mid-keystroke clamping on `input`, clamp + `soft < hard` enforcement only on `blur`/`Enter`, and `Escape` revert.
4. **7-chapter Home Tutorial Hub (`.wob`, Frontend + CSS + i18n):**
   - Upgrade `.wob` to the approved v5.1 layout (`calc(100dvh - <CI-height> - 80px)`, internal scroll, pinned footer, `max-width: 1280px` with an empty right-hand Release Notes DOM slot hook kept hidden/collapsed until populated) and 7 continuous chapters (`기본 1–3` -> `심화 4–7`):
     - Ch. 1: Harness & Basic Agent Tiers (preserve existing `dashboard-onboarding-harness.js` + `dashboard-onboarding-tiers.js` integrated drawer and core `agents.tier` `small..xlarge`).
     - Ch. 2: Workflow & Whiteboard (`workflow.lang`, `workflow.prefer_subagent` `on|off`, `workflow.whiteboard_enabled`, conceptual overview).
     - Ch. 3: Companion & Tour (preserve existing `.vrm` card, `'내 .vrm 적용'` upload button, and `'VRoid Hub ↗'` / `'VRoid Studio ↗'` guidance verbatim).
     - Ch. 4: Playbook Tier Routing (mount the single-source `.tr-card` returned by `WsSettingsTierRouting.render(ctx)` (agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js#L53-L78; agents-plugin-tool/internal/wsdashboard/assets/dashboard-settings-tiers.js#L736-L739) with `@container` responsiveness; no `agents.tier` duplication).
     - Ch. 5: Compaction & Context Management (`compaction.lead_mode`, `compaction.worker_mode`, `compaction.summary_mode`, shared `.cmp-widget`).
     - Ch. 6: Worktree Management (project-scoped `worktree_pool`, `worktree.nudge_stale_days`, `worktree.nudge_preserved_gb`, `worktree.profile.*` overview, isolation/parallel concepts).
     - Ch. 7: Review & Quality Gates (project-scoped `review.watermark_mode`, `review.watermark_merges`, `review.watermark_lines`, `review_phase`, `sage_review`, `sage_review_design` opt-in default `off`, `ticket_review_auto_ack`, conceptual overview).
   - Ensure zero raw `/settings?section=...` URLs in visible UI link text and zero developer/backward-compatibility disclaimers in user-facing copy. Provide localized strings across all 11 dashboard languages in `internal/wsi18n/tables/`.

**Verification expectations:**
- Go test suites on `w5090`: `wsconfig` compaction defaults & legacy parser compatibility, `wsagent` `stageCompactionNudge` hard-point vs native-window denominator unit tests, `config_manifest_parity` / catalog / i18n parity tests (`dashboard.lang_seeded` + all 11 locales).
- Browser/Playwright tests on `w5090`:
  - All 7 chapters navigate cleanly, Ch. 1 preserves Harness+Tiers drawer, Ch. 3 preserves `.vrm` upload & VRoid links, Ch. 4 mounts single-source `WsSettingsTierRouting` `.tr-card` without `agents.tier` duplication.
  - Shared compaction widget renders in Ch. 5 (`global` / `all`) and `/settings` compaction section (preserving scope, per-harness, reset, provenance, proposals, and sibling rows), saves `70%|<m>k` / `80%|<m>k` per key while keeping untouched legacy custom-`%` values intact, and updates the live `200k` and `1M` preview.
  - Numeric input UX verified on Ch. 5–7 and `/settings`: zero `type="number"`, focus/click selects full text, typing `"1"` -> `"18"` -> `"180"` is not clamped mid-keystroke, `Enter`/`blur` clamps bounds and `soft < hard`, `Escape` reverts.
  - One-time `workflow.lang` auto-seed sets `dashboard.lang_seeded=true` once and never overwrites an explicit `workflow.lang`.
  - Side-by-side visual capture comparison (wide desktop and narrow viewport) against `ai-docs/assets/mockups/261203/home-guide-release-notes/index.html` (commit `8dfbe2e5`).

### Result (e1ba275) - 2026-12-03

**Landed commits on `impl/develop/bully-hurt-karma` (base `0def3e0`):**
- `938fe7f` — Updated `CompactionDefaults` in `internal/wsconfig/compaction.go` to Lead `70%|180k` / `80%|250k` and Worker `70%|200k` / `80%|500k` while preserving the `80%` hard cap and `ParseThreshold` legacy parsing; updated `stageCompactionNudge` in `internal/wsagent/compaction.go` to compute usage/advisory percentages against the resolved finite positive hard point (falling back to native context window, suppressing when no positive denominator exists) and added unit tests covering both resolved hard-point and fallback paths.
- `2db338b` — Added global-only boolean `dashboard.lang_seeded` (default `false`) across `agents-plugin-wsflow/dashboard-config-manifest.json`, `internal/mcp/dashboard_config.go`, `internal/wsconfigservice/transfer_portability.go` (excluded `/excluded` matching `dashboard.onboarding_completed`), `internal/wsdashboard/assets/dashboard-settings-catalog.json`, `internal/mcp/testdata/settings-description-digests.json` (`7ce4ae68cec4d2b9`), and all 11 `internal/wsi18n/tables/*.json` tables, plus a T0 unknown-key round-trip preservation test in `internal/wsconfig/settings_compat_test.go`.
- `726307a` — Added shared classic-script `WsNumericInput` (`dashboard-numeric-input.js`) and `WsCompactionWidget` (`dashboard-compaction-widget.js`, `dashboard-compaction-widget.css`), bundled into both main dashboard and `/settings`, integrated into `/settings` compaction (preserving bucket picker, active scope, per-key reset, provenance drawers, repo proposals, search/filter, and sibling rows) and `dashboard-settings-rows.js` (replacing `input[type="number"]`), with 11-locale `js.compaction_widget.*` strings and unit tests.
- `a4316d8` — Upgraded `.wob` to the 7-chapter Home Tutorial Hub (Basic 1–3: Harness+Tiers verbatim, Workflow & Whiteboard with live `wsi18n.Languages()` picker + one-time `workflow.lang` auto-seed independent of `ws_dashboard_lang`, Companion & Tour preserving `.vrm` upload and VRoid links verbatim; Advanced 4–7: interactive 3-stage diagram + lazy `/s/` `WsSettingsTierRouting.render(ctx)` mount with `@container tr-card` rules, Compaction modes + shared `WsCompactionWidget`, project-scoped Worktree controls + profile overview, project-scoped Review & Quality Gates with `sage_review_design` default `off`), zero raw `/settings?section=...` visible labels, zero dev disclaimers, 11-locale i18n, and expanded Node + Playwright coverage.
- `e1ba275` — Remediated the sole Important finding from `code-review-lite` (`7ee2dc1c-01-findings.md`): updated `getBoundsFor` and `siblingKFor` in `dashboard-compaction-widget.js` so editing hard against an untouched legacy soft sibling `>= 950k` clamps strictly above soft (`Math.floor(siblingK) + 1`) without rewriting the untouched legacy sibling, with unit and save-path regression tests.

**Empty Release Notes DOM slot contract (for `261203-feat-multilingual-release-notes-and-055-onboarding-docs`):**
- `[data-wob-slot="release-notes"]`: `<aside class="wob-rn-slot" hidden>` mounted as a right-hand sibling of `.wob` inside `.wob-stage` (`max-width: 1280px`; hub uses full stage width while hidden).
- `[data-wob-slot="release-notes-badge"]`: `<div class="wob-rn-badge-slot" hidden>` reserved in the hub header/stage for the collapsed Release Notes reopen badge.

**Decisions & compatibility:**
- T0 compatibility confirmed: `dashboard.lang_seeded` is additive global-only, preserved across unknown-key round-trips (`wsconfig/settings_compat_test.go`), and excluded from config transfer under `/excluded` (empty category, matching `dashboard.onboarding_completed` and `TransferClassification`).
- Legacy soft thresholds `>= 950k` preserve the untouched sibling and clamp edited hard to `Math.floor(siblingK) + 1` (mirroring the `siblingK <= 40k` soft guard) to maintain strict `soft < hard`.

**Verification:**
- Local Node unit tests (`frontend-compaction-widget.test.js`, `frontend-settings-bundle.test.js`, `testdata/onboarding.test.cjs`, `testdata/onboarding-tour.test.cjs`): 54/54 pass (`git diff --check` clean, LF verified).
- Remote `w5090` (`node build.mjs --install`, `generate-package-assets.py --check`, `go vet` across 7 packages, `go test -race -short` on `wsconfig`/`wsconfigservice`/`wspackage` and `wsagent` compaction/autocompact/nudge, `wsi18n` 11-locale parity + `TestEveryEnglishKeyIsUsed`, `mcp` dashboard/config/manifest/transfer/digest tests, `wsdashboard` unit + `TestTierRoutingUI` 47/47 + `TestSettingsTransferHooks` 7/7 + Playwright `TestOnboardingWizardBrowser`): PASS (pre-existing unrelated `develop` failures outside ticket scope: `mcp/TestHarnessWordingGolden`, `wsi18n/TestEveryUsedKeyIsInTheEnglishTable` on `gear.theme.auto*` in unchanged `pre_effects/dashboard.tmpl`, `wsdashboard/TestSettingsAndEmptyRootBrowser` footer count 4 vs 3 from pre-existing `Memo` button).
- Side-by-side visual comparison (1440×900 wide & 960×840 narrow captures vs `ai-docs/assets/mockups/261203/home-guide-release-notes/index.html`): match (temporary capture directory removed after inspection).
- 1-pass `code-review-lite`: 0 Critical, 1 Important (fixed in `e1ba275` and re-verified on `w5090`), 0 Minor.
