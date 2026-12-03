---
title: "설정 창 좌측 섹션·워크플로우 IA 재정비 및 통합 검색 도입"
blocked-by:
  - 261203-feat-home-tutorial-hub-and-compaction-ux
related:
  - 261203-feat-home-tutorial-hub-and-compaction-ux
---

# `/settings` Left-Rail IA Reorganization, Cross-Section Search & Unified Compaction Widget

## Context

`/settings` currently mixes workflow, system, adapter, and legacy knobs in an overgrown flat rail without grouping or search, exposes deprecated `workflow.profile`, and renders 4 legacy raw text inputs for compaction thresholds. A full 114+-key audit and interactive dark-theme visual mockup (`ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html` @ `fdcee97a19dc`) were reviewed and approved by the owner (`(26)=ok`).

In parallel, `e65d9ab18175` merged `ws-ext` into `develop`, adding the `extensions` section and `dashboard.extension_sources` (deduped from the `dashboard` adapter tab via `surface=extensions`), bringing the reorganized rail to **5 groups / 15 sections**. Additionally, the owner confirmed that the `/settings` Compaction section MUST reuse the exact single-source compaction threshold K-input widget built in `261203-feat-home-tutorial-hub-and-compaction-ux` (zero UI divergence between Home Tutorial Ch.5 and `/settings`).

## Decisions

- **(17)=a:** Option A lifecycle split across workflow sections (T0; keep all legacy `?section=...` URL aliases working).
- **(18)=a:** Add instant cross-section search across all `/settings` keys, localized labels, descriptions, and sections.
- **(19)=a & (26)=ok:** Approved visual mockup `ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html` (`fdcee97a19dc`) is the canonical layout reference.
- **(21)=a:** T0 UI deprecation of `workflow.profile` (`surface=deprecated`: hidden from default settings UI while backend/config parsing stays intact).
- **(22)=a + `e65d9ab18175` delta:** Full key reallocation into **5 `.sgroup-head` groups / 15 sections** (`system-adapters` group contains `hosted -> adapters -> extensions`; `dashboard.extension_sources` uses `surface=extensions` alongside `surface=voice` so the `dashboard` adapter tab keeps 10 visible keys).
- **Compaction widget single-source unification (owner confirmed):** Replace `/settings` Compaction section's legacy 4 plain text rows with the shared single-source K-input widget from `261203-feat-home-tutorial-hub-and-compaction-ux` (`type="text" inputmode="numeric"`, zero native spinners, auto-select full number on focus/click, free typing with zero mid-keystroke clamping, clamp & `soft < hard` on blur/Enter only, Escape reverts, live 1M-context preview, zero developer/compat disclaimers in user-facing copy).
- **Compatibility tier: T0.** No config key renames, deletions, or schema breaks; legacy `?section=` routes alias cleanly to their new sections; `workflow.profile` remains readable by backend.

## Constraints

- Read `ai-docs/manuals/config-settings-ui.md`, `ai-docs/manuals/dashboard-style.md`, `ai-docs/manuals/frontend-typescript.md`, `ai-docs/manuals/release-compatibility.md`, and `ai-docs/manuals/testing.md` before editing.
- Maintain catalog/manifest/i18n parity across all 11 dashboard locales (`config_registry.go`, `config-manifest.json`, `agy-config-manifest.json`, `dashboard-config-manifest.json`, `dashboard-settings*`, and locale bundles) per `config-settings-ui.md`.
- Rebase implementation on `develop >= e65d9ab18175` so the `extensions` section and `dashboard.extension_sources` (`surface=extensions`) are preserved intact.
- Do NOT duplicate compaction threshold UI logic; mount the shared widget module introduced by `261203-feat-home-tutorial-hub-and-compaction-ux`.
- Follow w5090 verification policy (no local `go test`; run Go + Playwright/TS checks on w5090).

## Phases

### Phase 1: Catalog & Manifest 5-Group / 15-Section Reallocation + `workflow.profile` Deprecation

**Goal:** Reallocate all settings keys into the approved 5-group / 15-section taxonomy (incorporating `e65d9ab18175`'s `extensions` section), mark `workflow.profile` as `surface=deprecated`, and preserve T0 section-route aliases.

**Changes:**
- Update `agents-plugin-tool/internal/mcp/config_registry.go` and `agents-plugin-tool/internal/wsdashboard/config_routes.go` (plus config manifests if section metadata lives there) to define the 5 groups (`.sgroup-head`) and 15 sections, mapping every catalog key to its target section (`extensions` under `system-adapters`, `dashboard.extension_sources` kept on `surface=extensions`).
- Mark `workflow.profile` with `surface=deprecated` so default `/settings` omits it while config reads/writes remain T0-compatible.
- Preserve legacy `?section=<old>` query parameter aliases redirecting/resolving cleanly to the new section IDs.
- Update all 11 dashboard locale bundles with localized group headings, section titles, and search UI copy per `config-settings-ui.md`.

**Verification:**
- Targeted `go test ./internal/mcp/... ./internal/wsdashboard/...` on w5090 verifying catalog completeness (zero orphaned/missing keys), `surface=deprecated` exclusion, `extensions` dedup, and legacy `?section=` alias resolution.

### Phase 2: Left-Rail `.sgroup-head` Grouping & Cross-Section Live Search UI

**Goal:** Implement the approved 5-group / 15-section rail layout and instant cross-section search matching `ai-docs/assets/mockups/261203/settings-workflow-ia-reorg/index.html` and `dashboard-style.md`.

**Changes:**
- Update `/settings` frontend modules (`agents-plugin-tool/frontend/` + generated assets per `frontend-typescript.md`, and/or `internal/wsdashboard/assets/dashboard-settings*`) to render `.sgroup-head` group headers and the 15 sections with borderless tonal surfaces (`dashboard-style.md`).
- Add a cross-section search input in the settings rail/header that filters across all 15 sections (matching key ID, localized title, description, and section name), shows match counts/grouped results, jumps to & highlights the matching setting row on selection, and supports keyboard clear (`Escape`).
- Ensure narrow/responsive viewports keep search and section switching clean.

**Verification:**
- Frontend TypeScript build + asset check + targeted Go/Playwright settings UI tests on w5090.

### Phase 3: Mount Shared Single-Source Compaction K-Input Widget in `/settings`

**Goal:** Unify `/settings` Compaction section with Home Tutorial Ch.5 by mounting the shared single-source compaction widget from `261203-feat-home-tutorial-hub-and-compaction-ux`.

**Changes:**
- Replace the legacy 4 plain-text compaction threshold inputs in the `/settings` Compaction section with a mount of the shared compaction threshold widget module (same `type="text" inputmode="numeric"`, auto-select on focus/click, zero mid-keystroke clamping, blur/Enter clamp with `soft < hard`, Escape revert, live 1M-context preview, and zero developer/compat disclaimers).
- Ensure saving from `/settings` uses the exact same proposal/save contract and preserves untouched legacy custom-% keys.
- Add end-to-end/Playwright verification covering group navigation, cross-section search, `workflow.profile` hidden, `extensions` section intact, legacy `?section=` alias, and shared compaction widget editing/saving in `/settings`.

**Verification:**
- Targeted `go test -race ./internal/mcp/... ./internal/wsdashboard/...` + Playwright settings verification on w5090.
