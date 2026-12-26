---
title: v0.57.0 공개 사이트 단순화·설치 페이지 분리·README 소스 빌드 및 motion-graphics 템플릿 설치
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: b0f943538e6de647
sage-review-completeness-reviewed: b0f943538e6de647
promoted: 2026-12-26
completed: 2026-12-26
---

# v0.57.0 Public Site Simplification, Install Page Split, README Build from Source, and Motion-Graphics Template Installation

## Background

Ahead of the `v0.57.0` public launch, the Werkschaft web surface and contributor onboarding need four coordinated updates on current `develop`:

1. `site/index.html` currently bundles a live stage mockup (`stage-real.js`), a 5-chapter sticky storyboard (`features.js`), and inline desktop download cards (`#download`), while `site/docs.html` holds legacy conceptual docs that overlap with the new 4-language video tour.
2. There is no dedicated `site/install.html` page for OS-aware Desktop downloads, SHA-256 checksums, and code-signing guidance, and `site/release-data.js` checked into `develop` is stale (`v0.54.2`).
3. `README.md` has no end-user `Build from source` section and links to `docs.html` in three places.
4. The reusable Swiss SVG `motion-graphics` paged-document template (extracted from the 2026-12-25 Werkschaft docs tour deck working artifact — not a ticket stem or tracked path — for `lead-coauthor-paged-document`) is staged and verified but not yet committed under `ai-docs/paged-templates/motion-graphics/`.

## Decisions

- **Public site IA and asset cleanup (confirmed via whiteboard (4282)=a, (4294)=a):**
  - Simplify `site/index.html` into a minimal single landing page: top bar (Werkschaft branding, light/dark toggle, EN/KO switcher, links to `./install.html`, `./changelog.html`, and `https://github.com/kang-sw/werkschaft`), focused hero with primary Download (`./install.html`) and GitHub CTAs, a scroll-down 4-language tour video section (EN, KO, JA, ZH-Hans language switcher), and a compact footer.
  - Remove legacy `index.html` storyboard/mockup assets no longer loaded by any page (`site/stage-real.js`, `site/stage-real.css`, `site/stage-board.css`, `site/features.js`, `site/features.css`, and unreferenced `site/companion-wave.png`) plus docs-only assets (`site/docs.js`, `site/docs.css`, `site/docs-i18n.js`) after verifying zero remaining references across `site/`.
  - Create `site/install.html` consuming Pages CI-generated `site/release-data.js` (`window.WS_RELEASE`), `site/download.js`, `site/download.css`, and `site/i18n.js`: OS-aware tabs (`mac`/`win`/`lin`), the 5 user-facing Desktop artifacts from `CORE_ASSETS` (`macDmg`, `winSetup` recommended, `winPortable`, `winMsi`, `linuxAppImage`; keeping updater-only `macUpdater` hidden from direct download links) plus `Werkschaft-SHA256SUMS`, code-signing policy / `#security` accordion, and no-JS / missing-data static fallback linking to `https://github.com/kang-sw/werkschaft/releases/latest`.
  - Convert `site/docs.html` into a minimal static HTML meta-refresh + canonical fallback redirect stub pointing to `./index.html` (GitHub Pages has no server-side redirects).
  - Preserve `site/changelog.html` (`changelog.js`, `changelog.css`, CI-generated `changelog-data.js`) and `site/remote/` (7-file Werkschaft Remote PWA built by `agents-plugin-tool/frontend/build.mjs --target=site`) untouched.
  - *Rejected:* Removing `changelog.html` ((4282) option b) — Pages CI maintains it automatically at zero cost; keeping legacy `docs.html` content live ((4282) option c) — blurs the landing + install IA; retaining `stage-real.js` and `features.js` on `index.html` ((4294) option b) — carries ~150 KB of unused JS/CSS and competes with the tour video.

- **4-language tour video hosting and embed (confirmed via whiteboard (4293)=a with Owner note):**
  - Host the four rendered 1080p tour MP4s (EN, KO, JA, ZH-Hans; ~46–54 MB each, ~203 MB total) as **GitHub Releases assets** (never committed into git or GitHub Pages).
  - Configure per-language release-asset MP4 URLs, subtitle `<track>` metadata, and poster/duration info in a dedicated `site/media-data.js` manifest consumed by `site/index.html`, rendering a clean native HTML5 `<video controls playsinline preload="metadata">` player with a graceful placeholder/fallback state until `v0.57.0` release assets are uploaded.
  - *Rejected:* YouTube embeds ((4293) option b) — rejected by Owner due to potential ad injection and third-party player chrome; committing ~203 MB of MP4 binaries to git/Pages ((4293) option c).

- **README.md updates (confirmed via whiteboard (4282)=a, (4290)=a, (4295)=ok):**
  - Add a `Build from source` section documenting verified toolchain prerequisites on `develop` (**Go 1.23+**, **Node 24+**, **Python 3**, **Electron 45.3.2**), the canonical release-style `ws-mcp` build command (`go build -trimpath -ldflags "-s -w -X main.version=$version" ./cmd/ws-mcp` — explicitly NOT `-tags wsdev` and NOT repo-internal `scripts/dev.py`), and a direct link to `agents-plugin-tool/desktop/README.md` for full macOS/Windows Desktop packaging steps rather than duplicating platform recipes.
  - Update legacy `docs.html` links in `README.md` and point Desktop download links to `https://kang-sw.github.io/werkschaft/install.html`.

- **Motion-graphics paged-document template installation (confirmed via whiteboard (4283)=a, (4290)=a, (4295)=ok):**
  - Install `ai-docs/paged-templates/motion-graphics/template.html` (6 distinct page kinds / 7 skeleton pages including light & dark `part-divider` variants) and `ai-docs/paged-templates/motion-graphics/template.md` for automatic discovery by `lead-coauthor-paged-document`. (Owner's global `~/.ws/paged-templates/motion-graphics/` copy is already installed and SHA-256 verified.)
  - *Rejected:* Promoting the concrete template into shipped `agents-plugin-wsflow/` starter templates ((4283) option b) — excluded by `261030-feat-lead-coauthor-paged-document`.

- **Legacy `#download` deep links (auto-confirmed technical, ticket-handler grounding q1):** keep an `id="download"` anchor on the new `site/index.html` Download CTA block over leaving the fragment dangling — untouched `site/changelog.html` (`./index.html#download` footer link) and external legacy `https://kang-sw.github.io/werkschaft/#download` links then still land on the `./install.html` CTA.
- **`SECURITY.md` download link (auto-confirmed technical, ticket-handler grounding q2):** retarget the `SECURITY.md` `### Verifying downloads` "download page" link from `https://kang-sw.github.io/werkschaft/#download` to `https://kang-sw.github.io/werkschaft/install.html` together with the README links, over leaving it on the landing page — the install page is where SHA-256 digests now render.

- **Motion-graphics template source (confirmed by lead (q3)):** the Owner-installed `~/.ws/paged-templates/motion-graphics/` (`template.html` SHA-256 `cb5bb013...`, `template.md` SHA-256 `3030322f...`, verified 2026-12-26) is the single authoritative source for `ai-docs/paged-templates/motion-graphics/`; the lead grants the implementer read access to that directory; if it is unreadable or a SHA-256 mismatches, the implementer stops with `blocked` instead of reconstructing.
  - *Rejected:* "source staging path or verified identical contents" — no in-repo staging path exists and a sandboxed worker could not reproduce the pinned bytes.

- **Compatibility tier:** `T0` transparent — static site pages, README documentation, repo-local `ai-docs/paged-templates/`, and site test scripts only. No MCP, store, wire-protocol, or `agents-plugin-wsflow/` changes.

## Constraints

- `site/i18n.js`, `site/app.js`, and `site/styles.css` are also loaded by untouched `site/changelog.html` (`app.js` also reads `release-data.js`); edits to them must keep every key/hook `changelog.html` uses (e.g. `nav.docs`, `nav.download`) working. `changelog.html`'s `./docs.html` nav link resolves through the redirect stub.
- Preserve `site/remote/` (7 deployed files: 6 tracked `icon-192.png`, `icon-512.png`, `icon.svg`, `index.html`, `manifest.webmanifest`, `sw.js` plus gitignored CI-built `app.mjs`) and `site/changelog.html` CI flow in `.github/workflows/pages.yml` untouched; every remaining `site/*.js` and `site/remote/*.{js,mjs}` must pass `node --check`.
- Migrate `scripts/test-werkschaft-release-data.mjs` so static GUI-only download fallback assertions (currently targeting `site/index.html` around lines 248–259) target `site/install.html`, `site/index.html` checks verify no stale version strings and clean `install.html` CTA contract, and `site/docs.html` checks (around lines 261–269) verify the redirect stub to `./index.html`.
- Retarget `scripts/verify-werkschaft-site.mjs` (optional manual Playwright verifier) from old `index.html` `#download` / storyboard selectors to `site/index.html` (minimal landing + 4-language video switcher + link to `install.html`) and `site/install.html` (OS tabs, 5 user-facing `CORE_ASSETS` + `Werkschaft-SHA256SUMS`, signing policy, missing-data / no-JS fallback, EN & KO, 1440px desktop & 390px mobile, 0 horizontal overflow). `CONTRIBUTING.md` requires desktop and mobile widths in English and Korean incl. each OS download choice; the 1440/390 viewports come from the current verifier's download loop. Drop the current storyboard viewport loop (1440/900/390, `.feat-stage-wrap`) together with `features.js`.
- `ai-docs/paged-templates/motion-graphics/{template.html,template.md}` must contain placeholder `[Bracket]` text only and zero private emails, home paths, tokens, or repo-specific content (match verified staged SHA-256s `cb5bb013df0ec3fe320b8d0400623a9836fac2fe8cdaa4dc12d34eb80968ce3d` and `3030322f77b60536d77930f6fd7332e2e41cbed21453714b398b89168f81c6f0`).
- Do not modify `agents-plugin-wsflow/` or `agents-plugin-tool/` runtime code in this ticket.
- Out of scope / deferred: uploading the four rendered MP4 binaries to the GitHub `v0.57.0` release (occurs at release cut once final KO v2 audio is approved; `site/media-data.js` keeps URLs cleanly swappable).

## Prior Decisions

- 261201-feat-ws-cross-platform-packaging-and-launch-surface (2026-12-01, Decisions): "(39)=a, (40), (41)=a: Public primary onboarding is GUI-app-only across three OSes. Windows setup.exe is primary, portable.zip and .msi secondary; macOS .dmg and Linux AppImage are primary for their OS" — bearing: supports
- 261201-feat-ws-cross-platform-packaging-and-launch-surface (2026-12-01, Decisions): "README.md gains an explicit Code Signing Policy referencing SECURITY.md and SignPath Foundation requirements. Clearly disclose unsigned Windows SmartScreen and macOS Gatekeeper behavior" — bearing: constrains
- 8d3831ec91 (2026-12-02, commit): "GitHub Latest owns every generated download URL and digest. Reject per-asset cross-version URLs; accept partial Latest without retaining an obsolete complete release." — bearing: constrains
- f81c11f7b1 (2026-11-29, commit): "production static site under site/ (Home, Docs, Changelog), GitHub Actions Pages workflow" — bearing: constrains (Docs page retirement stated in this ticket's Decisions (4282)=a)
- 423da5bf20 (2026-11-29, commit): "(1905)=a (English-only README centered on https://kang-sw.github.io/werkschaft/ with explicit Korean site pointer)" — bearing: constrains
- 261225-chore-readme-refresh-and-standalone-plugin-soft-deprecation (2026-12-26, commit 08438d8269): "docs: refresh README for v0.56.2 and mark standalone Claude/Codex plugins deprecated" — bearing: constrains
- 261030-feat-lead-coauthor-paged-document (2026-10-30, Decisions): "playbook ships no HTML template, no color tokens, and no style guidance" / "Rejected: shipping the seminar deck's skeleton as a template include." — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | site/index.html, new site/install.html + site/media-data.js, site/docs.html stub, 9 removed site assets, site/i18n.js/download.*, scripts/test-werkschaft-release-data.mjs, scripts/verify-werkschaft-site.mjs, README.md, SECURITY.md, ai-docs/paged-templates/motion-graphics/ |
| scope.surface | public-interface | public Pages URLs: new /install.html, /docs.html becomes redirect stub, /#download legacy anchor; README/SECURITY links; no Go/MCP/wsflow surface |
| scope.new_public_symbol | no | no Go/MCP/exported module symbol; new site-local media manifest global only |
| scope.new_type_contract | yes | site/media-data.js per-language manifest shape (MP4 URL, caption tracks, poster, duration) consumed by site/index.html |
| scope.test_surface | existing | scripts/test-werkschaft-release-data.mjs (L248-L269 targets index/docs), scripts/verify-werkschaft-site.mjs (#download + storyboard selectors) |
| complexity.reuse_points | confirmed | site/download.js + download.css + i18n.js + release-data.js reused by install.html; CORE_ASSETS from scripts/build-werkschaft-release-data.mjs#L21-L28; template from ~/.ws/paged-templates/motion-graphics/ SHA-256 match |
| complexity.side_effect_risk | moderate | i18n.js/app.js/styles.css shared with untouched changelog.html; 9 asset deletions; pages.yml node --check loop over site/*.js |
| risk.correctness | moderate | download UI relocation across OS tabs and actual/complete/missing/no-JS states; test assertions migrate files |
| risk.fit | moderate | IA change to landing + install split; video section ships in placeholder state until release assets upload |
| risk.test | moderate | CI (pages.yml) runs only node --test + node --check; Playwright verifier is manual and headless-only on Home Mac |
| risk.security_or_contract | moderate | SHA-256 digests and code-signing guidance move pages; legacy /docs.html and /#download URLs must keep resolving |

## Phases

### Phase 1: Public site simplification, install page split, README Build from source, and motion-graphics template install

1. **`site/install.html` & `site/index.html` split:**
   - Create `site/install.html` moving the full OS-aware Desktop downloads UI (`#download`, `download.js`, `download.css`, `release-data.js`, `i18n.js`, `#security` / code-signing policy, and no-JS fallback to `https://github.com/kang-sw/werkschaft/releases/latest`).
   - Rebuild `site/index.html` as a clean single landing page: header nav (`Home`, `Install`, `Changelog`, `GitHub`, theme & EN/KO toggles), concise hero with Download (`./install.html`) and GitHub CTAs, scroll-down 4-language tour video section driven by new `site/media-data.js` (EN / KO / JA / ZH-Hans tabs, native HTML5 `<video>` targeting GitHub Release asset URLs with graceful placeholder state when URLs are pending, plus caption track support), and compact footer. If `media-data.js` is missing, malformed, or a language has no URL yet, show a visible placeholder with a link to `https://github.com/kang-sw/werkschaft/releases/latest` — never an empty player and no console error.
   - Replace `site/docs.html` with a minimal meta-refresh redirect stub to `./index.html`.
   - Keep an `id="download"` anchor on the `index.html` Download CTA block (legacy `#download` deep links).
   - Remove unreferenced `stage-real.*`, `stage-board.css`, `features.*`, `docs.js`, `docs.css`, `docs-i18n.js`, and unreferenced `companion-wave.png` after verifying zero references across `site/` (today `stage-*`/`features.*` are referenced only by `index.html`, `companion-wave.png` only by `features.js`, `docs.*`/`docs-i18n.js` only by `docs.html`).
   - Keep `site/changelog.html` and `site/remote/` untouched.

2. **Site tests & Playwright verification script:**
   - Update `scripts/test-werkschaft-release-data.mjs` (static GUI-only onboarding checks on `install.html`, minimal `index.html` checks, `docs.html` redirect stub checks, and `changelog.html` checks) and ensure `site/media-data.js` passes `node --check`. Because CI (`pages.yml`) runs only this node test and `node --check`, assert explicitly: `install.html` static markup has the GitHub Latest fallback link, a `#security` / `Code Signing Policy` section, and no stale version strings or direct `/releases/download/` links; the rendered `install.html` download view still exposes the 5 user-facing `CORE_ASSETS` formats plus `Werkschaft-SHA256SUMS` and never `macUpdater`; `index.html` links `./install.html`, keeps `id="download"`, and loads no removed asset; `docs.html` is a meta-refresh + canonical stub to `./index.html`.
   - Retarget `scripts/verify-werkschaft-site.mjs` to exercise both `index.html` and `install.html` across EN/KO, desktop (1440px) and mobile (390px), light/dark, and `release-data.js` actual/complete/missing/no-JS states.

3. **`README.md`:**
   - Add `Build from source` (Go 1.23+, Node 24+, Python 3, Electron 45.3.2 citing `agents-plugin-tool/desktop/package.json` as the pin's source of truth, canonical `go build -trimpath -ldflags "-s -w -X main.version=$version" ./cmd/ws-mcp` run from `agents-plugin-tool/` where `go.mod` lives with `$version` set first (e.g. `version=0.57.0-dev`), linking `agents-plugin-tool/desktop/README.md`).
   - Update all `docs.html` references (3 today) and point Desktop download links (incl. the `#download` CTA) to `https://kang-sw.github.io/werkschaft/install.html`.
   - Retarget the `SECURITY.md` `### Verifying downloads` link from `/#download` to `install.html`.

4. **Repository-local `motion-graphics` template:**
   - Copy verified `template.html` (`cb5bb013...`) and `template.md` (`3030322f...`) byte-for-byte from `~/.ws/paged-templates/motion-graphics/` into `ai-docs/paged-templates/motion-graphics/` (lead-granted read access); if unreadable or a SHA-256 mismatches, stop with `blocked`.

5. **Verification boundary:**
   - `node --test scripts/test-werkschaft-release-data.mjs` passes cleanly.
   - `node --check` passes for all `site/*.js` and `site/remote/*.{js,mjs}`.
   - Headless Playwright run of `scripts/verify-werkschaft-site.mjs` passes on desktop (1440px) and mobile (390px) in EN and KO with zero console errors and zero horizontal overflow (never headful on Home Mac).
   - `ai-docs/paged-templates/motion-graphics/{template.html,template.md}` match expected SHA-256s, pass leak grep with zero hits, and `template.html` renders all 7 skeleton pages with zero overflow in headless Chromium.
   - `git diff -- site/remote/ site/changelog.html` is empty; no stale `docs.html` links remain in `README.md` or `site/index.html` / `site/install.html`; no `/#download` link remains in `README.md` or `SECURITY.md`.

### Result (fe055b8b5a) - 2026-12-26

Landed on `impl/develop/serve-boil-armed` over `dbabf7fd36..fe055b8b5a` (7 commits):

- `4fd7318234` motion-graphics template: `ai-docs/paged-templates/motion-graphics/{template.html,template.md}` copied byte-for-byte from `~/.ws/paged-templates/motion-graphics/` (SHA-256 `cb5bb013…68ce3d` / `3030322f…81c6f0` match; leak grep only false positives such as `.mask-line` and design "Tokens").
- `d786ec5f5b` spine: `site/media-data.js` (`window.WS_MEDIA.tour`: `fallbackUrl`, `defaultLang`, per-language `key/label/htmlLang/src/type/poster/durationSec/tracks[]`; all four `src` stay `null` until the v0.57.0 MP4 upload).
- `98be6000b1` site split: minimal `site/index.html` (nav Home/Install/Changelog/GitHub, theme + EN/KO, hero Download CTA block `id="download"` -> `./install.html`, GitHub CTA, no-JS `id="security"` Code Signing Policy link plus inline `#security` -> `./install.html#security` redirect, `#tour` section driven by new `site/tour.js` + `site/landing.css` with a placeholder for missing/malformed/pending/invalid/failed media); new `site/install.html` (OS tabs, 5 `CORE_ASSETS` + `Werkschaft-SHA256SUMS`, `#security` accordion, no-JS GitHub Latest fallback); `site/docs.html` meta-refresh + canonical + no-script stub; `app.js`/`i18n.js`/`styles.css` slimmed (stage/feature/docs/hero choreography and `ws.*`/`st.*`/`arch.*`/`feat.*` keys removed; every `changelog.html` key and hook kept); the 9 legacy assets removed.
- `de371f794f` + `a903a0ba31` tests: `scripts/test-werkschaft-release-data.mjs` checks moved to install/index/docs/changelog, plus a per-page i18n key test and media-manifest round-trips through the real `WsTour.normalize` for the shipped (pending) manifest and an in-memory published one, so the release-cut URL edit stays CI-green. `scripts/verify-werkschaft-site.mjs` now covers landing/install/changelog/docs (storyboard loop dropped).
- `15e8933835` + `fe055b8b5a` docs: README `## Build from source` (Go 1.23+, Node 24+, Python 3, Electron 45.3.2 pinned by `agents-plugin-tool/desktop/package.json`; from `agents-plugin-tool/`: `node frontend/build.mjs --install`, `python3 scripts/generate-package-assets.py`, then the canonical `go build -trimpath -ldflags "-s -w -X main.version=$version" ./cmd/ws-mcp`; not `-tags wsdev` / `scripts/dev.py`; links the desktop README). The 3 `docs.html` links now point to the site home `#tour` or to Build from source. The download CTA and the SECURITY.md `### Verifying downloads` link point to `install.html`.

Verification (final head `fe055b8b5a`):
- `node --check` on all `site/*.js` and `site/remote/*.{js,mjs}`: pass.
- `node --test scripts/test-werkschaft-release-data.mjs`: 17/17 pass.
- Headless Playwright `scripts/verify-werkschaft-site.mjs` (chrome-headless-shell): exit 0, 76 rendered states PASS. Covers landing/install/changelog in EN/KO, light/dark, 1440/390; install actual, complete-fixture, missing-data and no-JS states; media fixture/malformed/missing; docs redirect; `#security` deep links. Zero console errors and zero horizontal overflow.
- Template: SHA-256 match. All 7 skeleton pages render 1280x720 in headless Chromium with zero overflow and zero errors.
- No references remain to the 9 deleted assets (apart from the test's guard list). `git diff` over `site/remote/`, `site/changelog.*`, `site/release-data.js`, `.github/` and `agents-plugin-*` is empty. No `docs.html` link is left in README or the index/install pages, and no `/#download` link in README or SECURITY.

Review: full (correctness, fit, test, performance at large). Round 1 found two Importants: a README build without the generators, and a CI test that pinned the pending manifest. Both were fixed in `a903a0ba31`/`fe055b8b5a`, and Round 2 closure came back clean.

Decisions: `site/release-data.js` keeps its stale v0.54.2 snapshot because Pages CI regenerates it. `index.html` loads `release-data.js` only to show the version on its CTA. The `changelog.html` footer `#stage`/`#architecture`/`#features` anchors now land at the top of the landing page, since `changelog.html` must stay untouched.
