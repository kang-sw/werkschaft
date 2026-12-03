---
title: 11개 언어 내장 릴리즈 노트 UI·배포 작성 절차 및 0.55 온보딩 문서 동기화
blocked-by: 261203-feat-home-tutorial-hub-and-compaction-ux
related:
  261203-feat-home-tutorial-hub-and-compaction-ux: provides the 7-chapter Home Tutorial Hub shell and collapsible right-hand Release Notes slot
---

# Multilingual Embedded Release Notes UI, Ship Authoring Flow, and v0.55 Onboarding Docs Sync

## Background

Users upgrading Werkschaft currently have no in-app way to see what changed in a release in their chosen dashboard language, and releasing a new version has no structured step for authoring multilingual release notes while CI release builds run. Ahead of v0.55, we also need a concise sync of external onboarding/README documentation so it aligns with the new in-app 7-chapter Home Tutorial Hub (`261203-feat-home-tutorial-hub-and-compaction-ux`) without duplicating the full interactive guide externally.

Visual reference (approved v5.1 mockup, commit `8dfbe2e5`):
- `ai-docs/assets/mockups/261203/home-guide-release-notes/index.html` (with sibling `styles.css`, `app.js` — collapsible right-hand Release Notes side card on wide viewports and compact badge/popup on narrow viewports)

## Decisions

- **(02)=a — Embed static multilingual release notes in the Go binary via `go:embed` (T0):**
  - Store versioned multilingual release-notes data in tracked source files embedded into `ws-mcp`/dashboard via `go:embed` and served read-only (in-memory, zero runtime network calls, zero disk writes per `ai-docs/manuals/performance.md`).
  - Compatibility (T0): additive read-only embedded assets and endpoint/UI view; older binaries are unaffected and no shared store shape changes (`ai-docs/manuals/release-compatibility.md`).
  - Rejected: fetching release notes from GitHub/remote HTTP at runtime, or caching mutable release-notes files on disk.
- **(03)=a — Support all 11 dashboard languages (T0):**
  - Author and embed release notes for all 11 locales registered in `agents-plugin-tool/internal/wsi18n/`, switching automatically with the active dashboard UI language and falling back cleanly to `en` if an entry is ever absent.
  - Enforce 11-locale parity in Go unit tests so future releases cannot silently ship with missing languages or malformed entries.
  - Rejected: shipping English/Korean only or deferring remaining dashboard locales.
- **(04)=a — Add multilingual release-notes authoring step strictly to `ai-docs/ship/ws.md` (repo-local ship doc only):**
  - Document the release-notes authoring and 11-locale parity verification workflow inside `ai-docs/ship/ws.md`, scheduled during the `lead-ship` CI build wait window so authoring overlaps CI latency instead of extending release wall-clock time.
  - Explicitly leave the generic shipped `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md` untouched (per `AGENTS.md` Architecture Rule 4 and `ai-docs/manuals/shipped-surface-boundary.md`).
  - Rejected: modifying the shipped `lead-ship` playbook with devenv-specific release-notes steps.
- **(05)=a — Focus v0.55 pre-release onboarding on in-app Tutorial Hub + Release Notes with minimal external docs sync:**
  - Keep the primary onboarding experience inside the dashboard Home Tutorial Hub and in-app Release Notes; perform only a targeted, minimal sync of top-level `README.md` / repo user-facing onboarding docs (`site/` or docs entry points if present) to reflect v0.55 capabilities and point users to the in-app guide.
  - Rejected: writing a parallel multi-page external manual duplicating the in-app 7-chapter hub.

## Constraints

- **Implementation Conventions manuals to read before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (CRITICAL: never add repo-specific release-notes steps to `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`)
  - `ai-docs/manuals/release-compatibility.md` (keep all embedded/HTTP additions T0)
  - `ai-docs/manuals/performance.md` (embedded assets served purely from memory; zero runtime network fetches or disk writes)
  - `ai-docs/manuals/testing.md` (deterministic Go tests)
  - `ai-docs/manuals/dashboard-style.md` (Werkschaft borderless Material tonal surface system and dark-theme CSS tokens)
  - `ai-docs/manuals/frontend-typescript.md` (if authoring/editing TypeScript under `agents-plugin-tool/frontend/`)
- **Copy & link hygiene:** Keep release-notes copy clean and user-facing (no internal developer disclaimers or raw `/settings?section=...` URLs in visible text).
- **Prerequisite boundary:** Depends on `261203-feat-home-tutorial-hub-and-compaction-ux` landing the 7-chapter Home Tutorial Hub layout (`max-width: 1280px`) and its collapsible right-side slot hook.
- **Verification environment:** Run Go tests and Playwright browser suites on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run`.

## Prior Art

- Locale registry and tables: search `internal/wsi18n/tables/` under `agents-plugin-tool/`.
- Embedded dashboard assets and read-only HTTP routes: search `go:embed` in `agents-plugin-tool/internal/wsdashboard/`.
- Repo-specific release runbook: `ai-docs/ship/ws.md`.
- Home Tutorial Hub shell (prerequisite): `261203-feat-home-tutorial-hub-and-compaction-ux`.

## Phases

### Phase 1: Embed 11-Language Release Notes, Mount Home Release Notes UI, Update `ai-docs/ship/ws.md`, and Sync v0.55 Docs

Deliver the embedded release-notes subsystem, dashboard UI, release-process doc, and minimal v0.55 external docs sync in one cohesive slice:

1. **Embedded 11-language release notes store & read-only endpoint (Go):**
   - Create tracked structured release-notes assets (covering v0.55.0 highlights across all 11 locales registered in `internal/wsi18n/`) embedded via `go:embed` in `agents-plugin-tool/internal/wsdashboard/` (or a sibling internal package).
   - Expose the localized release notes to the dashboard via a lightweight read-only endpoint or inline home payload (served strictly from embedded memory; automatic fallback to `en` for unknown locales).
   - Add Go unit/parity tests verifying that every locale in `wsi18n` has valid, non-empty embedded release notes for each shipped version, that unknown locales fall back to `en`, and that serving performs zero disk writes or network calls.
2. **Release Notes UI integrated into Home Tutorial Hub (Frontend + CSS + i18n):**
   - Populate the Home Tutorial Hub's collapsible right-hand Release Notes side card on wide viewports (matching the approved v5.1 mockup `ai-docs/assets/mockups/261203/home-guide-release-notes/index.html`, commit `8dfbe2e5`), persisting collapse state so `.tr-card` retains full breathing room when collapsed.
   - Render a compact Release Notes badge/button opening a modal/popup drawer on narrow viewports where the side card does not fit.
   - Support switching between embedded versions (when more than one version is present) and reactive locale updates when the user changes the dashboard language (including from Ch. 2 `workflow.lang`).
3. **CI-wait multilingual release-notes authoring procedure (`ai-docs/ship/ws.md` only):**
   - Update `ai-docs/ship/ws.md` with a concise, repeatable procedure during the CI build wait window: draft structured English release highlights from the release range, translate/review across all 11 dashboard locales, run the Go locale-parity test, and commit the embedded release-notes files before finalizing the release.
   - Verify `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md` has zero diff.
4. **Minimal v0.55 external onboarding/README sync:**
   - Perform a targeted, minimal update to `README.md` and any active top-level user-facing onboarding docs (e.g., `site/` if present) to reflect v0.55's in-app 7-chapter Home Tutorial Hub and multilingual Release Notes without duplicating chapter content externally.

**Verification expectations:**
- Go tests on `w5090`: 11-locale release-notes parity & schema validation, `en` fallback behavior, read-only handler tests.
- Browser/Playwright tests on `w5090`:
  - Wide viewport renders the collapsible right-hand Release Notes side card alongside the Home Tutorial Hub and persists collapse/expand state.
  - Narrow viewport hides the side card and opens Release Notes cleanly via the compact badge/popup.
  - Changing dashboard UI language updates displayed Release Notes to the matching locale across supported languages.
  - Side-by-side visual capture comparison (wide expanded, wide collapsed, and narrow popup) against `ai-docs/assets/mockups/261203/home-guide-release-notes/index.html` (commit `8dfbe2e5`).
- Shipped-surface check: confirm `git diff` includes zero changes to `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`.
