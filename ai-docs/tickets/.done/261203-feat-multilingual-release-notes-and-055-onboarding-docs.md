---
title: 11개 언어 내장 릴리즈 노트 UI·배포 작성 절차 및 0.55 온보딩 문서 동기화
blocked-by: 261203-feat-home-tutorial-hub-and-compaction-ux
related:
  261203-feat-home-tutorial-hub-and-compaction-ux: provides the 7-chapter Home Tutorial Hub shell and collapsible right-hand Release Notes slot
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 627019062c948274
sage-review-completeness-reviewed: 627019062c948274
completed: 2026-12-03
---

# Multilingual Embedded Release Notes UI, Ship Authoring Flow, and v0.55 Onboarding Docs Sync

## Background

Users upgrading Werkschaft currently have no in-app way to see what changed in a release in their chosen dashboard language, and releasing a new version has no structured Pre-flight step for authoring and verifying multilingual release notes before freezing `<release-head>`. Ahead of v0.55, we also need a concise sync of external onboarding/README documentation so it aligns with the new in-app 7-chapter Home Tutorial Hub (`261203-feat-home-tutorial-hub-and-compaction-ux`) without duplicating the full interactive guide externally.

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
- **(04)=a — Add multilingual release-notes authoring step strictly to `ai-docs/ship/ws.md` (repo-local ship doc only; timing refined by `(40)=a`):**
  - Document the release-notes authoring and 11-locale parity verification workflow strictly inside `ai-docs/ship/ws.md`.
  - Explicitly leave the generic shipped `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md` untouched (per `AGENTS.md` Architecture Rule 4 and `ai-docs/manuals/shipped-surface-boundary.md`).
  - Rejected: modifying the shipped `lead-ship` playbook with devenv-specific release-notes steps.
- **(40)=a — Schedule embedded release-notes authoring in Pre-flight right after the version bump, before Pre-flight tests (`ci-test-shard.sh all`) and `<release-head>` freeze (refining `(04)`):**
  - Author, translate (all 11 locales), run the Go locale-parity test, and commit the embedded multilingual release-notes files on `release/<version>` during Pre-flight immediately after the version bump, before `ci-test-shard.sh all` and before freezing `<release-head>` for Publish `ws-mcp CI`.
  - Explicitly include this bounded release-notes authoring commit as a prescribed release-branch edit in `ai-docs/ship/ws.md` alongside the version bump, so both Pre-flight tests and Publish `ws-mcp CI` verify the exact final `<release-head>` required by `261110-feat-ws-ship-cut-point-release`.
  - Rejected: committing embedded release notes during Publish's `ws-mcp CI` wait window (conflicts with pinned `<release-head>` in `ai-docs/ship/ws.md:189-192,276-328` and `261110-feat-ws-ship-cut-point-release`), overlapping authoring with `w5090` `ci-test-shard.sh all` followed by a post-run commit (leaves local all-package tests one commit behind `<release-head>`), or requiring a separate pre-cut commit on `develop`.
- **(05)=a — Focus v0.55 pre-release onboarding on in-app Tutorial Hub + Release Notes with minimal external docs sync:**
  - Keep the primary onboarding experience inside the dashboard Home Tutorial Hub and in-app Release Notes; perform only a targeted, minimal sync of top-level `README.md` / repo user-facing onboarding docs (`site/` or docs entry points if present) to reflect v0.55 capabilities and point users to the in-app guide.
  - Rejected: writing a parallel multi-page external manual duplicating the in-app 7-chapter hub.
- **(46)=a — Keep `workflow.lang` (agent conversation language) and `ws_dashboard_lang` (dashboard UI + Release Notes language) independent:**
  - Release Notes follow the active dashboard UI display language (`ws_dashboard_lang` / `Accept-Language`, updated via the dashboard header language selector) per `(03)=a`, and stay completely independent of `workflow.lang` edits in Home Tutorial Hub Ch. 2.
  - Rejected: coupling Ch. 2 `workflow.lang` changes to `ws_dashboard_lang`, or making Release Notes prefer `workflow.lang` over `ws_dashboard_lang`.
- **(49) [technical] Unmatched binary versions default to newest embedded release notes, and Pre-flight re-keys on tag-collision patch re-bump:**
  - When the running binary's version has no exact entry in the embedded release-notes store (e.g., dev builds or a subsequent patch release without dedicated notes), default to displaying the newest embedded entry (highest SemVer). In `ai-docs/ship/ws.md` Pre-flight, if the unclaimed-tag check (`ai-docs/ship/ws.md:153-156`) bumps the patch version again after release-notes authoring, re-key/update the authored entry to the final version before running Pre-flight tests and recording `<release-head>`.
  - Rejected: showing an empty card on dev/patch builds, or leaving a stale version key after a tag-collision patch bump.
- **(50) [technical] Persist Release Notes collapse state in browser `localStorage` and own mounting into the Hub's empty right-hand slot hook:**
  - Store the wide-viewport collapse state in browser `localStorage` rather than adding a `wsconfig` key (avoiding unnecessary manifest/catalog/i18n/daemon-storage churn for pure per-browser viewport preference). Mount the Release Notes side card, collapse toggle, and narrow-viewport badge/popup into the DOM slot hook exposed by `261203-feat-home-tutorial-hub-and-compaction-ux` and unhide the slot upon mount (the hub keeps the slot hidden/collapsed while empty).
  - Rejected: adding a global `wsconfig` key for viewport panel collapse state, or splitting collapse-toggle ownership across both tickets.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-wsflow/, agents-plugin-tool/)
- Convention: ai-docs/manuals/skill-authoring.md (declared for agents-plugin-wsflow/rsrc/, agents-plugin-wsflow/skills/, agents-plugin-tool/internal/wsdoc/conventions/)
- Convention: ai-docs/manuals/wsflow-mirroring.md (declared for agents-plugin-wsflow/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wswhiteboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-typescript.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/generated/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)

- **Implementation Conventions manuals to read before editing:**
  - `ai-docs/manuals/shipped-surface-boundary.md` (CRITICAL: never add repo-specific release-notes steps to `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`)
  - `ai-docs/manuals/release-compatibility.md` (keep all embedded/HTTP additions T0)
  - `ai-docs/manuals/performance.md` (embedded assets served purely from memory; zero runtime network fetches or disk writes)
  - `ai-docs/manuals/testing.md` (deterministic Go tests)
  - `ai-docs/manuals/dashboard-style.md` (Werkschaft borderless Material tonal surface system and dark-theme CSS tokens)
  - `ai-docs/manuals/frontend-typescript.md` (if authoring/editing TypeScript under `agents-plugin-tool/frontend/`)
- **Copy & link hygiene:** Keep release-notes copy clean and user-facing (no internal developer disclaimers or raw `/settings?section=...` URLs in visible text).
- **Prerequisite boundary:** Depends on `261203-feat-home-tutorial-hub-and-compaction-ux` landing the 7-chapter Home Tutorial Hub layout (`max-width: 1280px`) and its collapsible right-side slot hook. (pending 261203-feat-home-tutorial-hub-and-compaction-ux)
- **Verification environment:** Run Go tests and Playwright browser suites on `w5090` via `D:/sys_lock.sh remote w5090 parallel-run`.

## Prior Art

- Locale registry and tables: search `internal/wsi18n/tables/` under `agents-plugin-tool/`.
- Embedded dashboard assets and read-only HTTP routes: search `go:embed` in `agents-plugin-tool/internal/wsdashboard/`.
- Repo-specific release runbook: `ai-docs/ship/ws.md`.
- Home Tutorial Hub shell (prerequisite): `261203-feat-home-tutorial-hub-and-compaction-ux`.

## Prior Decisions

- 261203-feat-home-tutorial-hub-and-compaction-ux (2026-12-03, Decisions): "Approved v5.1 UI geometry, chapter structure, numeric input UX, and copy hygiene" — bearing: supports
- 76e36931 (2026-12-03, commit): "Restructures TOC into 7 continuous chapters (기본 1-3 -> 심화 4-7)" — bearing: supports
- 261201-feat-ws-cross-platform-packaging-and-launch-surface (2026-12-02, Result): "GUI-only primary onboarding across the three OS selectors, Windows setup primary with portable/MSI secondary, macOS DMG and Linux AppImage." — bearing: constrains
- 261110-feat-ws-ship-cut-point-release (2026-11-10, Decisions): "CI and the main promotion already target that SHA, so comparing the moving tip adds waiting and no safety." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | agents-plugin-tool/internal/wsdashboard/, agents-plugin-tool/internal/wsi18n/, ai-docs/ship/ws.md, README.md, site/ |
| scope.surface | public-interface | new localized dashboard HTTP/payload surface and user-facing UI; exact endpoint remains unspecified |
| scope.new_public_symbol | unknown | no Go symbol name or visibility specified |
| scope.new_type_contract | yes | structured versioned 11-locale assets and read-only endpoint or inline payload require a new data contract |
| scope.test_surface | unknown | new Go parity and browser coverage required, but test filenames and existing-file versus new-file placement unspecified |
| complexity.reuse_points | confirmed | wsi18n.Languages and Default in agents-plugin-tool/internal/wsi18n/i18n.go#L34-L38 and #L111-L115; go:embed dashboardFS in agents-plugin-tool/internal/wsdashboard/pages.go#L32-L35 |
| complexity.side_effect_risk | moderate | collapse persistence and ship authoring commits interact with existing UI state and pinned release SHA |
| risk.correctness | moderate | version selection, locale fallback, reactive updates, and embedded bytes must agree with the shipped binary |
| risk.fit | moderate | integration hook awaits prerequisite; README/site sync must preserve desktop-first onboarding |
| risk.test | moderate | 11-language parity and responsive persistence require backend and real-browser checks; concrete test files unspecified |
| risk.security_or_contract | moderate | new HTTP/payload contract and release finalization must preserve read-only behavior and CI verification of the tagged SHA |

## Phases

### Phase 1: Embed 11-Language Release Notes, Mount Home Release Notes UI, Update `ai-docs/ship/ws.md`, and Sync v0.55 Docs

Deliver the embedded release-notes subsystem, dashboard UI, release-process doc, and minimal v0.55 external docs sync in one cohesive slice:

1. **Embedded 11-language release notes store & read-only endpoint (Go):**
   - Create tracked structured release-notes assets (covering v0.55.0 highlights across all 11 locales registered in `internal/wsi18n/`) embedded via `go:embed` in `agents-plugin-tool/internal/wsdashboard/` (or a sibling internal package).
   - Expose the localized release notes to the dashboard via a lightweight read-only endpoint or inline home payload (served strictly from embedded memory; automatic fallback to `en` for unknown locales; default to the newest embedded version by SemVer when the running binary version has no exact match).
   - Add Go unit/parity tests verifying that every locale in `wsi18n` has valid, non-empty embedded release notes for each shipped version, that unknown locales fall back to `en`, that unmatched binary versions select the newest entry, and that serving performs zero disk writes or network calls.
2. **Release Notes UI integrated into Home Tutorial Hub (Frontend + CSS + i18n):**
   - Mount the collapsible right-hand Release Notes side card and its collapse toggle into the Home Tutorial Hub's right-hand DOM slot hook on wide viewports (unhiding the slot once mounted and matching the approved v5.1 mockup `ai-docs/assets/mockups/261203/home-guide-release-notes/index.html`, commit `8dfbe2e5`), persisting collapse state in browser `localStorage` so `.tr-card` retains full breathing room when collapsed. (pending 261203-feat-home-tutorial-hub-and-compaction-ux)
   - Render a compact Release Notes badge/button opening a modal/popup drawer on narrow viewports where the side card does not fit.
   - Support switching between embedded versions (when more than one version is present) and reactive locale updates when the user changes the dashboard UI language (`ws_dashboard_lang` / header language selector; independent from Ch. 2 `workflow.lang` per `(46)=a`). (pending 261203-feat-home-tutorial-hub-and-compaction-ux)
3. **Pre-flight multilingual release-notes authoring procedure (`ai-docs/ship/ws.md` only):**
   - Update `ai-docs/ship/ws.md` to add a concise, repeatable authoring step in Pre-flight on `release/<version>` right after the version bump and before Pre-flight tests (`ci-test-shard.sh all`) and `<release-head>` freeze (noting it as a prescribed release-branch edit alongside the version bump, and instructing a version re-key if the unclaimed-tag check at `ws.md:153-156` bumps the patch again): draft structured English release highlights from the release range, translate/review across all 11 dashboard locales, run the Go locale-parity test, and commit the embedded release-notes files so both Pre-flight tests and Publish `ws-mcp CI` verify the exact final `<release-head>`.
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

### Result (b1c20600) - 2026-12-03

- **Landed (commits `4846f342..b1c20600` on `impl/develop/chimp-tilt-ruse`):**
  1. **Embedded 11-language release notes store & read-only endpoint (`4846f342`, `b1c20600`):**
     - Added tracked per-version 11-locale release-notes JSON files under `agents-plugin-tool/internal/wsdashboard/release_notes/` (`v0.55.0.json`, `v0.54.1.json`, all 11 `wsi18n` locales, LF-only, <40,960 B, user-facing copy hygiene verified).
     - Added `agents-plugin-tool/internal/wsdashboard/release_notes.go` (`go:embed`, `sync.Once` in-memory store, SemVer descending sort via `CompareVersions`, exact match or newest-SemVer fallback per `(49)`, `en` locale fallback per `(03)=a`, read-only `GET`/`HEAD` `/api/release-notes` registered in `daemon_http.go` with `Cache-Control: no-store`, zero disk writes, zero network calls, T0 compatibility).
     - Added version-invariant Go parity, copy-hygiene, fallback, synthetic version-selection (new release + tag-collision re-key), and HTTP handler tests in `agents-plugin-tool/internal/wsdashboard/release_notes_test.go`.
  2. **Home Tutorial Hub Release Notes UI, styling, 11-locale chrome i18n, and tests (`20bddad3`, `b1c20600`):**
     - Added `dashboard-onboarding-release-notes.js` and `dashboard-onboarding-release-notes.css` (`wob-rn-*` prefix, borderless Material tonal surfaces, zero `:has(`, zero defensive `typeof`), registered in `pages.go` (40,741 B) and mounted/disposed from `dashboard-onboarding.js`, with `--wob-rn-w` default set to `272px` in `dashboard-onboarding.css`.
     - Mounted the collapsible right-hand Release Notes side card on wide viewports (unhiding `[data-wob-slot="release-notes"]`), persisting wide collapse state and unread state in `localStorage` (`ws.onboarding.releaseNotes.collapsed`, `ws.onboarding.releaseNotes.readVersion`), rendering the compact TOC badge and unclipped floating popover drawer on narrow or collapsed-wide viewports (with Pin-to-side on wide, click-outside & Escape focus return), version switching, and reactive `html[data-lang]` updates independent of Ch. 2 `workflow.lang` per `(46)=a`.
     - Added 10 `js.onboarding.rn.*` UI chrome keys across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` tables.
     - Updated oversized `testdata/onboarding.test.cjs` (-41 B) and `testdata/onboarding.browser.cjs` (-959 B) with `<=0 B` net growth, and added dedicated `testdata/onboarding-release-notes.test.cjs` (`TestOnboardingReleaseNotesClient`) and `testdata/onboarding-release-notes.browser.cjs` (`TestOnboardingReleaseNotesBrowser`).
  3. **Pre-flight multilingual release-notes procedure & v0.55 onboarding docs sync (`14d2c693`):**
     - Updated `ai-docs/ship/ws.md` (Frozen branch + Pre-flight) with the bounded 11-locale release-notes authoring, parity verification, commit, and tag-collision patch re-key procedure before `generate-package-assets.py`, `ci-test-shard.sh all`, and `<release-head>` freeze. Verified zero diff on `agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`.
     - Added minimal GUI-first v0.55 pointers to the in-app 7-chapter Home Tutorial Hub and 11-language Release Notes in `README.md`, `site/docs.html`, and `site/docs-i18n.js` (EN & KO).
- **Verification (local macOS):**
  - `go test -v -count=1 -run "TestReleaseNotes|TestOnboarding|TestHomeOnboarding" ./internal/wsdashboard`: PASS (`TestHomeOnboardingContracts` 31/31, `TestHomeOnboardingTourContracts` 14/14, `TestOnboardingReleaseNotesClient` 5/5, `TestReleaseNotes*` 4/4).
  - `go vet ./internal/wsdashboard ./internal/wsi18n`: PASS.
  - `go test -count=1 -run "TestOtherTablesHoldOnlyEnglishKeysAndNames|TestOtherTablesHoldEveryEnglishKey|TestPlaceholdersMatchEnglish|TestPluralKeysComeInPairs" ./internal/wsi18n`: PASS (0 failures on any `js.onboarding.rn.*` key; `TestCSSClassesDoNotCollideAcrossModules` 0 collisions for `wob-rn-*`).
  - `WS_PLAYWRIGHT_MODULE=... go test -v -count=1 -run "TestOnboardingWizardBrowser|TestOnboardingReleaseNotesBrowser" ./internal/wsdashboard`: PASS (`TestOnboardingWizardBrowser` 14.47s, `TestOnboardingReleaseNotesBrowser` 3.16s).
  - `node --check site/docs-i18n.js`: PASS; `git diff --check 393f3255..HEAD`: clean; `git diff 393f3255..HEAD -- agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md`: empty.
  - Visual comparison vs approved v5.1 mockup (`ai-docs/assets/mockups/261203/home-guide-release-notes/index.html`, commit `8dfbe2e5`):
    - compared `/tmp/ws-rn-shots/rn-wide-expanded-dark.png` vs `/tmp/ws-rn-shots/mockup-wide-expanded.png`: match
    - compared `/tmp/ws-rn-shots/rn-wide-collapsed-dark.png` vs `/tmp/ws-rn-shots/mockup-wide-collapsed.png`: match
    - compared `/tmp/ws-rn-shots/rn-narrow-popup-dark.png` vs `/tmp/ws-rn-shots/mockup-narrow-popup.png`: match
- **Review (`code-review-lite`, one pass):**
  - Resolved the single Important finding (`9929c07c-01-findings.md`) in `b1c20600` by replacing hardcoded `v0.55.0`/`v0.54.1` assertions in `release_notes_test.go` and `testdata/onboarding-release-notes.browser.cjs` with version-invariant checks, filename-to-version parity, and synthetic fixtures for newer-release additions and tag-collision re-keys.
- **Decisions:**
  - Used `NARROW_PX = 960` against `.wob-stage` width (`window.innerWidth` fallback) because Home renders inside a framed iframe beside the ~260px docked session rail (`1440px` outer viewport -> `~1180px` wide card; `1024px` outer viewport -> `~764px` narrow badge/popup).
  - Mounted the floating popover drawer onto `.wob-stage` with viewport-clamped `position: fixed` coordinates so `.wob` (`overflow: hidden`) and `.wob-toc` (`236px`) never clip the drawer.
  - Placed new unit and Playwright tests in dedicated `onboarding-release-notes.*.cjs` files so existing oversized `onboarding.test.cjs` and `onboarding.browser.cjs` maintain `<= 0 B` net growth.


## Resolution (2026-12-03)

Completed Phase 1 on impl/develop/chimp-tilt-ruse (commits 4846f342..b1c20600): shipped embedded 11-locale release notes store and GET /api/release-notes endpoint, mounted collapsible/responsive Home Tutorial Hub Release Notes UI with 11-locale chrome i18n and localStorage persistence, documented the Pre-flight multilingual release-notes procedure in ai-docs/ship/ws.md (leaving agents-plugin-wsflow/rsrc/lead-ship/lead-ship.md untouched), synced README.md and site/docs* for v0.55, verified locally with Go/Node/Playwright suites and side-by-side visual comparisons against the approved v5.1 mockup, and resolved the single code-review-lite Important finding.
