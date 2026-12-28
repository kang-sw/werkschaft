---
title: "앱 Home(시작 가이드) 인앱 스트리밍 Intro 영상 페이지 추가"
blocked-by:
  - 261228-feat-site-tour-player-autohide-and-11-locale-cc
related:
  261228-feat-site-tour-player-autohide-and-11-locale-cc: prerequisite (delivers 7 missing EN VTT tracks and updates site/media-data.js + release-data tests)
  261227-feat-v057-site-dark-cockpit-rework-and-en-4lang-subs: prior art (public-site custom tour player)
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 52fcde1189c97e4f
sage-review-completeness-reviewed: 52fcde1189c97e4f
promoted: 2026-12-28
completed: 2026-12-29
---

# Dashboard Home In-App Streaming Intro Video Page

## Background

Werkschaft Dashboard Home (Getting Started / onboarding, classic JS under `agents-plugin-tool/internal/wsdashboard/assets/dashboard-onboarding*.js`) currently walks new users through text setup steps with a right-side Release Notes card, with no in-app way to watch the Werkschaft product tour or future intro videos.

The public website (`site/tour.js`, `site/media-data.js`, `site/captions/`, `site/posters/`) already ships a custom tour video player backed by GitHub Pages (`https://kang-sw.github.io/werkschaft/`, `.github/workflows/pages.yml:3`, `README.md:2`) and GitHub Release MP4 assets. However:
1. `site/media-data.js:28-90` exposes a single-video JS global (`window.WS_MEDIA`) rather than a multi-video JSON manifest consumable by both the public site and the desktop/dashboard app.
2. GitHub Release MP4 assets omit `Access-Control-Allow-Origin` (`site/media-data.js:18-22`), so `<video>` must play without `crossorigin`, which requires `<track>` VTT captions to be served same-origin (via daemon proxy) rather than cross-origin.
3. Dashboard Home TOC mapping (`dashboard-onboarding-render.js:252-256`) currently maps `.wob-toc-item` by array index to setup chapters, and background revalidation (`dashboard-onboarding.js:303-323,381-392`) calls `go()`, which would overwrite an open Intro view unless guarded.

The Owner approved the interactive mockup at `ai-docs/assets/mockups/261228/home-intro-video/index.html` (committed `db1ce4679fd8`, landed on `develop` at `d54d3c45fac2`) and settled all product/UX choices (`(10167)`–`(10170)=a`, `(10200)`–`(10203)=a`).

## Decisions

- **(10167)=a (Owner confirmed) — Preserve default Home landing, unnumbered top-left Intro TOC entry, and two-stage lazy loading:**
  - Keep existing default entry behavior (first incomplete setup step; `?onboarding=1` and workflow-mode `page0` precedence unchanged per `dashboard-onboarding.js:147-159,315`).
  - Place **Intro** as an unnumbered top-left TOC item above the Basic/Advanced step groups (excluded from step progress counts).
  - Perform zero remote network requests while on normal setup steps; fetch the remote manifest and posters only when the user clicks Intro, and start streaming the MP4 video only when the user initiates playback.
  - *Rejected:* Auto-landing on Intro or eagerly fetching remote media on Home mount.

- **(10168)=a (Owner confirmed) — Shared public GitHub Pages JSON manifest + daemon proxy/cache + GitHub Release MP4 assets:**
  - Use one public GitHub Pages JSON manifest as the shared source of truth for both the public website and the in-app Home Intro view.
  - Proxy and cache manifest, posters, and VTT captions through the Werkschaft daemon (same-origin for the dashboard, avoiding CORS conflicts with `<video>` playback); keep MP4 binaries on versioned or media-only GitHub Release tags so new videos can be added without shipping an app update.
  - *Rejected:* Bundling videos inside the desktop/daemon binary or hardcoding video lists inside the app.

- **(10169)=a (Owner confirmed) — Port custom tour player into Home Intro with full locale/CC/auto-hide/error/fallback parity:**
  - Port the custom player experience into Home Intro: locale-matched dubbing (`ko, en, ja, zh-Hans`; fallback `en`), English-dub fallback with user-locale CC auto-enabled, 11-locale CC switching (`en, ko, ja, zh-Hans, zh-Hant, es, fr, de, pt-BR, ru, it`), 2.5 s auto-hiding playbar (pinned while paused, seeking, CC select focused, or keyboard focus-visible), loading skeleton, offline/timeout error card with Retry + external-browser fallback (`window.open` / `target=_blank` -> Electron `shell.openExternal`), and keyboard shortcuts (`Space`/`k`, Left/Right ±5 s, `Escape`).
  - *Rejected:* Embedding an unstyled native `<video>` tag or linking only to an external website.

- **(10170)=a & (10201)=a (Owner confirmed) — Approved interactive mockup as visual and behavioral reference for `v0.57.2`:**
  - Approved interactive reference: `ai-docs/assets/mockups/261228/home-intro-video/index.html` (companion files: `app.js`, `styles.css`, `mock-api.js`, `fixtures.js`, `captions.js`, the six tracked text files; the referenced `./assets/` poster previews are absent from this worktree, while the four source posters exist under `site/posters/`).
  - Proceeds into this `v0.57.2` actionable feature ticket incorporating `SECURITY.md` network-boundary documentation and the 11-locale CC tracks delivered by `261228-feat-site-tour-player-autohide-and-11-locale-cc`.
  - *Rejected:* Further mockup iteration before drafting.

- **(10200)=a (Owner confirmed) — Auto-enable CC only when app language differs from dubbing language:**
  - When app locale matches the selected dubbing language (e.g., `ko` app with `ko` dub, `en` app with `en` dub, `ja` app with `ja` dub, `zh-Hans` app with `zh-Hans` dub), start with CC OFF (user can turn CC on manually from the CC selector).
  - When app locale falls back to `en` dubbing (e.g., `de, es, fr, it, pt-BR, ru, zh-Hant`), auto-enable CC in the user's app locale and show the auto-CC indicator chip (manual CC selection clears the chip).
  - *Rejected:* Option `b` — enabling CC by default on same-language dubbing.

- **(10202)=a (Owner confirmed) — Auto-collapse right-side Release Notes card while viewing Intro:**
  - Entering the Intro tab automatically collapses the right-side Release Notes card into the existing TOC badge + popover (`dashboard-onboarding-release-notes.js`), maximizing video player width even on wide desktop viewports (1280px–1440px+), and restores normal Release Notes visibility behavior when returning to setup steps.
  - *Rejected:* Option `b` — keeping the right-side Release Notes card permanently expanded beside the video player.

- **(10203)=a (Owner confirmed) — Auto-hide bottom video-selector card strip when only 1 video exists:**
  - Hide the bottom horizontal video-selector strip (`.no-strip` layout enlarging the main player) when the manifest contains only 1 video, and automatically render the horizontal scrollable card strip whenever 2 or more videos are present.
  - *Rejected:* Option `b` — always showing the bottom card strip for a single video.

- **(10235)=ok (announced; settled autonomously under active rubber-stamp ON on `site-homepage-intro-video-261228`) — Ticket stem, prerequisite ordering, and `T0` compatibility tier:**
  - Stem `261228-feat-home-in-app-streaming-intro-video`, standalone actionable `feat` ticket targeting `v0.57.2`, `blocked-by: 261228-feat-site-tour-player-autohide-and-11-locale-cc` (ensures all 17 VTTs exist in `site/captions/` and eliminates merge conflicts on `site/media-data.js` and `scripts/test-werkschaft-release-data.mjs`).
  - Compatibility tier **T0** vs `v0.57.1`: additive daemon proxy HTTP endpoints under `/api/onboarding/intro/*` and additive public `site/media.json` manifest; older binaries ignore both and experience no behavior or data impact. Append a T0 Compat Ledger row in `ai-docs/manuals/release-compatibility.md` (next free row).

- **(10236)=ok (technical; settled autonomously under active rubber-stamp ON on `site-homepage-intro-video-261228`) — Canonical public Pages manifest (`site/media.json`), site sync, daemon proxy safety contract, and `SECURITY.md` update:**
  - **Canonical URL & manifest:** Publish `site/media.json` at `https://kang-sw.github.io/werkschaft/media.json` (this repo has no `site/CNAME` and configures `https://kang-sw.github.io/werkschaft/` in `.github/workflows/pages.yml:3` and `README.md:2`). Literal production JSON schema (`schemaVersion: 1`) follows below. The approved mockup fixture at `ai-docs/assets/mockups/261228/home-intro-video/fixtures.js#L6-L28` is illustrative rather than schema-identical: it uses string titles/summaries, caption language-code arrays, local poster paths, and sample entries, without `fallbackUrl` or `defaultDub`. The production contract below remains the chosen schema:
    ```json
    {
      "schemaVersion": 1,
      "fallbackUrl": "https://kang-sw.github.io/werkschaft/#tour",
      "videos": [
        {
          "id": "product-tour",
          "title": { "en": "...", "ko": "..." },
          "summary": { "en": "...", "ko": "..." },
          "defaultDub": "en",
          "variants": {
            "en": {
              "durationSec": 300,
              "poster": "posters/werkschaft-tour-en.jpg",
              "media": {
                "releaseTag": "v0.57.1",
                "file": "werkschaft-tour-en.mp4",
                "type": "video/mp4"
              },
              "captions": [
                { "srclang": "en", "label": "English", "src": "captions/werkschaft-tour-en-en.vtt" }
              ]
            }
          }
        }
      ]
    }
    ```
  - Keep `site/media-data.js` (`window.WS_MEDIA`, consumed by `site/tour.js`) synchronized with `site/media.json` through the field projection in `(10243)` via a parity assertion in `scripts/test-werkschaft-release-data.mjs` (or generating `media-data.js` from `media.json`) so public site and app never drift.
  - **Daemon proxy endpoints (T0):**
    - `GET /api/onboarding/intro/manifest` — fetches and caches `https://kang-sw.github.io/werkschaft/media.json` (10 s timeout, 256 KiB cap, bounded TTL cache, JSON content-type validation, `schemaVersion == 1` validation, rewrites relative poster/caption paths to same-origin `/api/onboarding/intro/asset?path=...` URLs while computing direct GitHub Release MP4 URLs `https://github.com/kang-sw/werkschaft/releases/download/<releaseTag>/<file>` after strict tag/filename validation).
    - `GET /api/onboarding/intro/asset?path=<relative-path>` — strict allowlist permitting only `posters/<safe-file>.(jpg|jpeg|webp|png)` and `captions/<safe-file>.vtt` (rejects `..`, leading `/`, query/fragment, backslashes, or arbitrary hosts), fetches from `https://kang-sw.github.io/werkschaft/<path>` with bounded timeout (15 s posters / 10 s captions), bounded byte cap (2 MiB posters / 512 KiB captions), bounded LRU/TTL memory cache (fixed max entries & byte ceiling per `performance.md`), zero cookies/auth headers forwarded, `Referrer-Policy: no-referrer`, and safe MIME allowlist (`image/jpeg`, `image/webp`, `image/png`, `text/vtt; charset=utf-8`).
    - *Rejected:* Direct cross-origin browser fetch to GitHub Pages (breaks `<track>` when `<video>` omits `crossorigin` for GitHub Release MP4s and bypasses daemon timeout/caching/allowlist enforcement).
  - **Network boundary disclosure:** Update `SECURITY.md:60-65` with an explicit bullet documenting user-initiated Intro tab fetches to `https://kang-sw.github.io/werkschaft/` (manifest, posters, VTT captions via daemon proxy) and GitHub Releases (MP4 streaming on play).

- **(10237)=ok (technical; settled autonomously under active rubber-stamp ON on `site-homepage-intro-video-261228`) — Frontend TS module boundary, TOC/revalidation isolation, 11-locale i18n, and single cohesive phase:**
  - Author the new Intro player/manifest/locale-matching/auto-hide logic in TypeScript under `agents-plugin-tool/frontend/src/` (compiled to `agents-plugin-tool/internal/wsdashboard/assets/generated/` and registered in `pages.go` + `asset_source_test.go`, per `frontend-authoring.md:29-36`), mounted cleanly from the classic onboarding controller (`dashboard-onboarding.js`, `dashboard-onboarding-render.js`, `dashboard-onboarding-release-notes.js`).
  - Render the Intro TOC entry with a dedicated non-chapter class/attribute (`.wob-toc-intro`, NOT `.wob-toc-item`) so `dashboard-onboarding-render.js:252-256` chapter-index mapping and `aria-current` never shift.
  - Guard `load()` and `afterRefresh()` (`dashboard-onboarding.js:303-323,381-392`) so background revalidation never navigates away from or overwrites an open Intro view.
  - Pause active playback on shell `'shown'` / `visibilitychange` (`dashboard-onboarding.js:423-442`) and tear down timers, listeners, and media elements inside `disposeStep` (`dashboard-onboarding-render.js:301-305`).
  - Add all `js.onboarding.intro.*` keys across all 11 `agents-plugin-tool/internal/wsi18n/tables/*.json` locales (`de, en, es, fr, it, ja, ko, pt-BR, ru, zh-Hans, zh-Hant`), including complete localized language names for `es, pt-BR, ru, it` omitted in the mockup's `LANG_KO` stub; register any new infinite CSS animations in the budget allowlist at `css_animation_invariant_test.go:61-63`.
  - Keep all deliverables in a single cohesive `Phase 1`.
  - *Rejected:* Writing new player logic inline inside classic `dashboard-onboarding.js` (violates `frontend-authoring.md`) or splitting proxy and UI into separate phases.

- **(10238)=a (policy; settled autonomously under active rubber-stamp ON on `site-homepage-intro-video-261228`) — Promote to `ready/` immediately for `v0.57.2` execution via Home Main:**
  - Promote `261228-feat-home-in-app-streaming-intro-video` to `ready/` for `v0.57.2` (queued behind prerequisite `261228-feat-site-tour-player-autohide-and-11-locale-cc`).
  - *Rejected:* Option `b` — parking in `todo/` backlog.

- **(10240) — Hermetic reference poster mapping (auto-confirmed technical; grounding decision gap):** Supply the four existing `site/posters/werkschaft-tour-*.jpg` files at the approved mockup's `./assets/` URLs through the local capture harness when rendering the reference. The tracked mockup has six text files and no `assets/` directory (`fixtures.js#L9`, `app.js#L571`; `rg --files ai-docs/assets/mockups/261228/home-intro-video`). Record the mapping with the side-by-side capture evidence in `### Result`. *Rejected:* Committing duplicate poster binaries or changing the approved visual layout to work around missing reference assets.

- **(10241) — Available CC tracks and manual dub switching (auto-confirmed technical; design autonomous finding):** The 11-locale selector applies to the EN variant after the prerequisite lands. Every variant lists only `Off` plus its own valid `captions[]`; current KO/JA/zh-Hans variants have two tracks each. Apply `(10200)` auto-CC and its indicator only during initial app-locale/dub matching. A manual dub switch keeps the selected CC locale if the destination variant has it, otherwise selects `Off`, and always clears the auto-CC chip. *Rejected:* Offering unavailable VTTs, fabricating the mockup's sample subtitles, or reapplying initial auto-CC on each manual dub change.
- **(10242) — Manifest field and proxy failure contract (auto-confirmed technical; design/completeness autonomous findings):** Require root `schemaVersion: 1` and a `videos` array; `fallbackUrl` is optional under `(10244)`. A valid video requires `id`, `title` and `summary` locale maps with nonempty `en` strings, `defaultDub` naming a valid variant, and `variants`. A valid variant requires positive `durationSec`, an allowed `poster` path, a `media` descriptor (`releaseTag`, `file`, `type: video/mp4`), and a `captions` array; each caption requires nonempty `srclang`, `label`, and an allowed `src` path. Display title/summary using the exact app locale, then `en`. The daemon retains validated release descriptors and adds `media.src` computed from the fixed GitHub Release base; it never trusts an upstream absolute MP4 URL. Poster and caption `src` values are rewritten to daemon asset URLs. Fail the whole fetch on invalid JSON, unsupported schema version, an oversized body, or invalid required root fields. Drop invalid captions, variants, or videos individually with a daemon log line; a video whose default variant was discarded is invalid. If no playable video remains, show the error card. Ignore unrecognized fields. Bound tags to 1–128 ASCII characters starting with an alphanumeric and continuing with alphanumerics, dot, underscore or hyphen, rejecting double dots; permit media-only tags as well as version tags. Filenames must be safe single-component MP4 basenames. Refuse every manifest/poster/VTT upstream redirect, following `updates_cache.go#L321-L331`. *Rejected:* Whole-manifest failure for a single bad entry, version-only tag validation, following redirects, or treating the illustrative mockup as the wire schema.
- **(10243) — Legacy public-site parity projection (auto-confirmed technical; design/completeness autonomous findings):** Compare the `product-tour` video's dub keys/default dub, computed Release MP4 URLs, poster paths, durations, and caption locale/label/path inventory with the legacy `WS_MEDIA.tour` projection, normalizing relative `./` paths. Preserve the legacy switcher order, labels, `htmlLang`, and caption `kind`/`default` semantics; validate those legacy metadata independently. Localized video title/summary fields have no legacy counterpart. Keep the app's Pages tour fallback and the site's GitHub Releases latest fallback separate deliberately. The allowed assertion-or-generation implementation choice in `(10236)` remains open to the implementer. *Rejected:* Byte equality of the different shapes or replacing the site's error fallback with a link back to its own tour section.
- **(10244) — Manifest-independent external fallback (auto-confirmed technical; design/completeness autonomous findings):** Keep `https://kang-sw.github.io/werkschaft/#tour` as the built-in client fallback, usable before or after any manifest failure. Accept a manifest `fallbackUrl` override only if it is a valid HTTPS URL without credentials; otherwise retain the built-in default. Render it as a user-initiated external link. *Rejected:* Depending on a successfully loaded manifest to offer the manifest-error fallback.
- **(10245) — Release Notes suppression preserves user state (auto-confirmed technical; design autonomous finding):** Add an Intro-only suppression method on the Release Notes returned handle. Suppress the right-side card without changing its prior pinned/collapsed choice; restore that choice when leaving Intro. Hide or disable the popover Pin action while Intro is active. *Rejected:* Restoring with unconditional `setCollapsed(false)`, changing the default collapsed state, or allowing Pin to reopen the card alongside Intro.
- **(10246) — Pause only on becoming unseen (auto-confirmed technical; design autonomous finding):** Register through the existing controller visibility watchers (`dashboard-onboarding.js#L437-L442`). Pause only when their `seen` value becomes false due to shell `shown: false` or document hidden; becoming visible does not pause or automatically resume playback. Dispose the watcher with the player. *Rejected:* Pausing on both values of `shown`/`visibilitychange` or resuming without a new user action.
- **(10247) — Verification of stated state contracts (auto-confirmed technical; completeness autonomous finding, with design's explicit CC/guard checks):** Extend the Phase 1 test list to assert loading skeleton, keyboard shortcuts, hidden-only pause with no automatic resume, iframe fullscreen or expanded fallback with focus return, non-English dub CC choices/manual switching, schema failure granularity/redirect refusal, separate parity fallbacks, and restoration of prior Release Notes state. *Rejected:* Relying on static goal text or screenshots alone to prove these behavioral requirements.

- **(10248) — Dub fallback and state across video cards (auto-confirmed technical; design/completeness delta autonomous findings):** On initial matching, choose the app-locale dub if available, otherwise `en` if available, otherwise the video's validated `defaultDub`. The shipped `product-tour` includes EN, so `(10200)` retains its English-dub fallback. Initial auto-CC requires a different dub language and an available caption matching the app locale; otherwise CC is `Off`. On a manual video-card switch, keep the current dub if the destination video has it, otherwise choose that video's `defaultDub`; preserve the selected CC locale only if the destination variant has it, otherwise choose `Off`, and clear the auto-CC chip. Test a second video missing the previous dub/CC and an initial video without EN. *Rejected:* Assuming all future videos contain every dub/track, ignoring `defaultDub`, or selecting an unavailable source.

## Constraints

- Convention: ai-docs/manuals/shipped-surface-boundary.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/release-compatibility.md (declared for agents-plugin-tool/internal/)
- Convention: ai-docs/manuals/performance.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/testing.md (declared for agents-plugin-tool/)
- Convention: ai-docs/manuals/dashboard-style.md (declared for agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- Convention: ai-docs/manuals/frontend-authoring.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, agents-plugin-tool/internal/wsdashboard/generated_assets.go)
- Convention: ai-docs/manuals/live-ui-workflow.md (declared for agents-plugin-tool/frontend/, agents-plugin-tool/internal/wsdashboard/assets/, ai-docs/assets/mockups/)
- **Binding manuals (`AGENTS.md` `### Implementation Conventions`):**
  - `ai-docs/manuals/shipped-surface-boundary.md` (`agents-plugin-tool/`)
  - `ai-docs/manuals/release-compatibility.md` (`agents-plugin-tool/internal/`)
  - `ai-docs/manuals/performance.md` (`agents-plugin-tool/`) — bounded cache entries/bytes, no unbounded remote asset residency
  - `ai-docs/manuals/testing.md` (`agents-plugin-tool/`) — condition-based waits only, zero raw sleeps
  - `ai-docs/manuals/dashboard-style.md` (`agents-plugin-tool/internal/wsdashboard/assets/`, `ai-docs/assets/mockups/`)
  - `ai-docs/manuals/frontend-authoring.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`, `generated_assets.go`)
  - `ai-docs/manuals/live-ui-workflow.md` (`agents-plugin-tool/frontend/`, `agents-plugin-tool/internal/wsdashboard/assets/`)
- **No external network access in unit/browser tests:** All Go, Node, and Playwright tests must mock/intercept the upstream Pages origin locally (zero live requests to GitHub Pages or GitHub Releases).
- **No windowed Electron on Home Mac (`rule.no-windowed-electron-on-home-mac`):** Browser verification uses headless Playwright (`chrome-headless-shell`), never windowed Electron on the Home Mac.
- **No `main` push / no Pages deploy during implementation:** Land on `develop`; `.github/workflows/pages.yml#L18-L37` accepts `main` site-path pushes, stable tag pushes, published releases, successful stable-tag release-workflow completion, and manual dispatch; `develop` pushes do not trigger it. Its artifact includes all of `site/` (`#L139-L143`), so `site/media.json` needs no new deploy rule.
- **i18n completeness (`wsi18n/keys_test.go`):** Every `js.onboarding.intro.*` key must exist across all 11 locale JSON tables with zero unused `en.json` keys and valid placeholders.
- **CSS & asset ordering guards:** Preserve deterministic asset registration order (`internal/wsdashboard/pages.go:265-276,461-463`, `asset_source_test.go:46-47`) and register any new infinite CSS animations in `css_animation_invariant_test.go:61-63`.
- **Iframe fullscreen sanity:** Dashboard Home can be hosted inside the same-origin shell iframe (`assets/dashboard-shell-host.js:587-600`); verify `allowfullscreen` / fullscreen behavior or clean expanded fallback without trapping focus.

- **Implementation landing prerequisite:** Dispatch and implementation wait until `261228-feat-site-tour-player-autohide-and-11-locale-cc` has landed; its `ready/` state satisfies promotion only. Recheck the blocker before implementation.

## Prior Art

- Approved interactive mockup: `ai-docs/assets/mockups/261228/home-intro-video/index.html` (`app.js`, `styles.css`, `mock-api.js`, `fixtures.js`, `captions.js`).
- Dashboard Home / onboarding: `agents-plugin-tool/internal/wsdashboard/assets/dashboard.tmpl:611`, `dashboard-onboarding.js:17-29,147-159,258-265,315-323,381-391,420-442`, `dashboard-onboarding-render.js:41,77-99,123-215,243-256,301-305`, `dashboard-onboarding-release-notes.js:12,29-32,81-149,297,340`, `dashboard-onboarding.css`, `dashboard-onboarding-release-notes.css`.
- Daemon HTTP routes, CSP, and outbound-fetch precedents: `agents-plugin-tool/internal/wsdashboard/daemon_http.go:92`, `release_notes.go:15`, `pages.go:265-276,461-463`, `page_history_routes.go:276-295,318-330`, `updates_cache.go:324`, `companion_pack_fetch.go:594`, `scenery_place_fetch.go:65`, `ext_mail_remote_images.go:103-128`.
- Electron external-link & fullscreen policy: `agents-plugin-tool/desktop/electron/main-policy.cjs:29-50,147-163`, `main.cjs:357-361,397-424`.
- Public site media & CI tests: `site/media-data.js:1-90`, `site/tour.js:55-86,358`, `site/captions/`, `site/posters/`, `.github/workflows/pages.yml`, `scripts/test-werkschaft-release-data.mjs:1260-1363`.
- Security & i18n: `SECURITY.md:44-65`, `agents-plugin-tool/internal/wsi18n/tables/*.json` (`js.onboarding.*`), `i18n.go:160-190`, `keys_test.go`.

- Grounded inventory: `site/media-data.js#L28-L89` describes one video, four dubs/posters and ten current VTTs (EN four; KO/JA/zh-Hans two each). The seven additional EN VTTs and seventeen-track inventory are pending `261228-feat-site-tour-player-autohide-and-11-locale-cc`; its two phases have no `### Result` in this checkout. `site/media.json` and `js.onboarding.intro.*` do not exist yet (bounded search of `site/`, `scripts/`, and `agents-plugin-tool/`).
- Existing public-site shape: `WS_MEDIA.tour` has `fallbackUrl` pointing to GitHub Releases latest, `defaultLang`, and ordered `languages` with `key`, `label`, `htmlLang`, `src`, and `tracks` including `kind`/`default` (`site/media-data.js#L28-L89`); the consumer normalizes that shape in `site/tour.js#L56-L86`. The production JSON example above instead has a Pages tour fallback, localized titles, videos/variants, release descriptors, and caption objects. Current KO source uses `v0.57.2`; EN/JA/zh-Hans use `v0.57.1` (`site/media-data.js#L37-L78`; prior commit `b0ba1c407c`). Live MP4 availability and response headers have not been fetched during grounding.
- Generated asset lookup and classic embedding also run through `generated_assets.go#L15-L44` and the optional-fragment list in `pages.go#L978-L997`; these are existing registration surfaces alongside the asset assembly tests.
- The right-side Release Notes controller's `setCollapsed` is currently private (`assets/dashboard-onboarding-release-notes.js#L150-L154`, returned handle `#L362-L385`). Shell iframe construction does not set fullscreen permission attributes (`assets/dashboard-shell-host.js#L587-L596`); fullscreen rendering is unverified until implementation verification. Current `sessionPageCSP` and `writeHTML` defaults contain no `default-src` or `media-src` restriction (`page_history_routes.go#L286-L291`, `#L318-L321`); direct Release MP4 loading is not currently blocked by those policies.
- The reference has only six tracked text files and references missing local poster URLs; render its four posters through the hermetic capture mapping in `(10240)`. No existing Home Intro side-by-side captures were found in the tracked tree; Phase 1 requires new comparison evidence after implementation.

## Prior Decisions

- b0ba1c407c (2026-12-28, commit): "EN, JA and ZH-Hans tour MP4s deliberately stay on the immutable v0.57.1 release assets." — bearing: constrains
- 261228-feat-site-tour-player-autohide-and-11-locale-cc (2026-12-28, Decisions): "Auto-hide bottom playbar on BOTH fullscreen and inline playback" — bearing: constrains
- 05d6f25174 (2026-12-27, commit): "Settings and onboarding workflow-mode fallback UI and WsShell.railActiveWorkspace stay; only the parent-shell publish path is removed." — bearing: constrains
- 4aad93fc3f (2026-12-24, commit): "Implements Wave 2 P3-1 (261224-refactor-split-dashboard-voice-onboarding-iife-wave2) under Owner decisions (6927)=a, (6928)=a, and (7140)" — bearing: constrains
- f61421544c (2026-12-23, commit): "Gated Tutorial Hub rendering on global_workflow_mode.configured_mode without flashing or triggering hub side effects" — bearing: constrains
- a4316d83ea (2026-12-03, commit): "Expanded the Home onboarding card into the 7-chapter Home Tutorial Hub across Basic (Harnesses, Workflow & Whiteboard, Companion & Tour)" — bearing: supports

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | Phase 1 names site/media.json, site/media-data.js, scripts/test-werkschaft-release-data.mjs, SECURITY.md, internal/wsdashboard/, frontend/src/, and eleven internal/wsi18n/tables/ files |
| scope.surface | cross-module | Public static site JSON and legacy WS_MEDIA consumer, daemon HTTP proxy, frontend player, onboarding controller, and locale tables; site/tour.js#L56-L86; internal/wsdashboard/daemon_http.go#L43-L92 |
| scope.new_public_symbol | yes | New GET /api/onboarding/intro/manifest and GET /api/onboarding/intro/asset endpoints in Phase 1; no current onboarding/intro route found in agents-plugin-tool/ |
| scope.new_type_contract | yes | Decision 10236 defines new schemaVersion 1 videos/variants/captions JSON and same-origin proxy response rewriting; current WS_MEDIA.tour shape at site/media-data.js#L28-L89 |
| scope.test_surface | new-files | Phase 1 adds Go proxy tests and frontend/src/**/*.test.ts, and extends existing onboarding browser/VM and scripts/test-werkschaft-release-data.mjs suites |
| complexity.reuse_points | confirmed | site/tour.js#L146-L348 captions/player/dispose; internal/wsdashboard/updates_cache.go#L321-L331 HTTP client; ext_mail_remote_images.go#L100-L133 MIME/transport guards; assets/dashboard-onboarding-render.js#L301-L305 disposeStep |
| complexity.side_effect_risk | moderate | New bounded shared HTTP cache, player timers/listeners and controller view transitions; performance.md#L20; assets/dashboard-onboarding.js#L303-L323 and #L381-L442 |
| risk.correctness | moderate | Schema normalization, rewritten URLs, locale fallback/CC, lazy MP4 load, and refresh/disposal interact across Phase 1; site/media-data.js#L28-L89; assets/dashboard-onboarding-render.js#L243-L305 |
| risk.fit | moderate | Dedicated Intro view joins classic chapter indexing and TS asset registration, private Release Notes collapse state and iframe hosting; assets/dashboard-onboarding-render.js#L252-L256; pages.go#L978-L997; assets/dashboard-onboarding-release-notes.js#L150-L154 |
| risk.test | moderate | Hermetic HTTP/media fixtures and new TS tests plus live player lifecycle/visual checks; current test selection needs actual HomeOnboarding, DashboardAssetSourceAssembly and CSSInfiniteAnimationBudget names; Phase 1 verification; reference poster mapping in decision 10240 |
| risk.security_or_contract | high | New remote JSON and asset proxy accepts manifest/path inputs across an HTTP boundary; Phase 1 requires strict path/MIME/size/timeout and cache bounds, no credential forwarding, and T0 ledger entry; internal/wsdashboard/access.go#L228-L250; SECURITY.md#L56-L65 |

## Phases

### Phase 1: Shared Public `site/media.json`, Daemon Intro Proxy, `SECURITY.md`, and Dashboard Home Intro UI

**Goals:**
1. **Public site shared JSON manifest (`site/media.json`) & parity checks:**
   - Add `site/media.json` (`schemaVersion: 1`, canonical URL `https://kang-sw.github.io/werkschaft/media.json`) listing the current `product-tour` video with all 4 dubs (`en, ko, ja, zh-Hans`), 4 posters, and all 17 VTT tracks (including the 7 new EN VTT tracks from prerequisite `261228-feat-site-tour-player-autohide-and-11-locale-cc`).
   - Keep the video/dub/media/poster/duration/caption projection in `site/media-data.js` (`window.WS_MEDIA`) in lockstep with `site/media.json` per `(10243)`, preserving separate fallback URLs, and extend `scripts/test-werkschaft-release-data.mjs` to validate `site/media.json` schema, asset existence, release tag/file format, and the `(10243)` parity projection with `site/media-data.js`.
2. **Daemon Intro proxy & bounded cache (`internal/wsdashboard/`):**
   - Implement `GET /api/onboarding/intro/manifest` and `GET /api/onboarding/intro/asset?path=<relpath>` (configurable upstream base URL for hermetic tests, pinned in production to `https://kang-sw.github.io/werkschaft/`).
   - Enforce strict path allowlist (`posters/*`, `captions/*.vtt`, zero traversal/host-escape), HTTPS-only, no cookie/auth forwarding, `Referrer-Policy: no-referrer`, bounded timeouts (10 s manifest/caption, 15 s poster), bounded byte caps, bounded LRU/TTL cache, safe MIME validation, and manifest URL rewriting so posters/captions serve same-origin while MP4 streams directly from validated GitHub Release URLs on play.
   - Implement `(10242)` field validation, English title/summary fallback, `media.src` output, entry-level filtering, zero-playable error, media-only tag support, and redirect refusal for all three proxied resource types.
   - Add a T0 Compat Ledger row in `ai-docs/manuals/release-compatibility.md` (next free row) for the additive `/api/onboarding/intro/*` endpoints and `site/media.json` contract.
   - Update `SECURITY.md:60-65` with the explicit Intro tab remote network bullet.
3. **Dashboard Home Intro UI, TS player module, Release Notes auto-collapse, and 11-locale i18n:**
   - Implement the Intro player, initial locale-matching (`(10200)=a`: CC OFF on same-language dub, CC auto-ON + chip on English-dub fallback), variant-available CC switching (11 locales on EN; `Off` plus the active variant's tracks on other dubs) and manual dub switching per `(10241)`, initial fallback and cross-video state carry-over per `(10248)`, 2.5 s auto-hide controls (`inert` when hidden + focus restore + caption shift), loading skeleton, timeout/offline error card with Retry + manifest-independent external-browser fallback per `(10244)`, keyboard shortcuts, and 1-vs-multi video card strip (`(10203)=a`: hidden when 1 video, scrollable strip when >=2) in TypeScript under `agents-plugin-tool/frontend/src/` built to `internal/wsdashboard/assets/generated/`.
   - Wire the unnumbered top-left Intro TOC item (`.wob-toc-intro`, isolated from `.wob-toc-item` chapter indexing), zero-network default Step 1 entry (`(10167)=a`), background-revalidation guard in `dashboard-onboarding.js`, auto-collapse of right-side Release Notes on Intro (`(10202)=a`) with restoration of the prior pinned/collapsed choice on step navigation and Intro-time Pin suppression per `(10245)`, pause only when the existing visibility watcher reports `seen: false` with no automatic resume per `(10246)`, and cleanup in `disposeStep`.
   - Register generated assets in `pages.go` + `asset_source_test.go`, register any new infinite CSS animations in `css_animation_invariant_test.go`, and add all `js.onboarding.intro.*` strings across all 11 `internal/wsi18n/tables/*.json` locales.
4. **Tests & visual side-by-side comparison:**
   - Add Go unit/HTTP tests for the daemon Intro proxy (allowlist, traversal refusal, size/timeout caps, cache hit/TTL, MIME filtering, manifest rewriting including `media.src`, unknown-field tolerance, missing required fields, invalid caption/variant/video filtering, unsupported schema/oversized/invalid JSON failures, zero playable videos, valid media-only tags, redirect refusal for manifest/poster/VTT, upstream failure -> clean error status).
   - Add frontend Node unit tests under `agents-plugin-tool/frontend/src/**/*.test.ts` (`frontend/package.json#L8`, `ai-docs/manuals/frontend-authoring.md#L42-L63`); classic onboarding VM suites remain under `internal/wsdashboard/testdata/*.test.cjs` and are selected by `frontend/test-node-suites.mjs`. Cover locale matching (`(10200)=a`), manifest normalization, 1-vs-multi strip rule (`(10203)=a`), auto-hide state machine, English title/summary fallback, built-in fallback when the manifest fails, invalid fallback-URL refusal, non-English dub CC choices plus manual switching (preserve available CC, otherwise `Off`, always clear chip), initial fallback without EN, and multi-video carry-over where the destination lacks the prior dub/CC per `(10248)`.
   - Add onboarding browser tests (`internal/wsdashboard/onboarding_browser_test.go` / `testdata/onboarding*.cjs`) verifying: default landing makes 0 Intro network requests; clicking Intro loads manifest/posters without fetching MP4; clicking Play starts MP4 load; same-lang dub starts CC OFF while non-dub locale auto-enables CC; Release Notes auto-collapses on Intro and restores on step navigation; 1-video hides strip while >=2 videos render strip; error/Retry/external-browser fallback works; background revalidate does not clobber open Intro; loading skeleton appears while manifest/posters are pending; Space/k, Left/Right ±5 s and Escape work; shell hidden/document hidden pauses while shown/visible does not pause or automatically resume; iframe fullscreen succeeds or expanded fallback restores focus; prior pinned/collapsed Release Notes state is restored and Pin cannot reopen it during Intro; and `disposeStep` cancels timers/listeners/watchers and releases media. Include KO or JA dub cases to assert `(10241)` and a second video with missing previous dub/CC to assert `(10248)`.
   - Capture headless Playwright screenshots of the implemented Home Intro view (light & dark themes, 1-video hidden strip, Release Notes auto-collapsed, error/loading state) and perform a side-by-side comparison against the approved mockup `ai-docs/assets/mockups/261228/home-intro-video/index.html`, recording findings and the local reference poster mapping from `(10240)` in `### Result`.

**Verification:**
- `node --test scripts/test-werkschaft-release-data.mjs` passes (including `site/media.json` schema + parity checks).
- `node agents-plugin-tool/frontend/build.mjs --install`, `npm run --prefix agents-plugin-tool/frontend verify` (`typecheck`, `npm test`, `test:node`, and `contract`, per `frontend/package.json#L7-L13`), and `python3 agents-plugin-tool/scripts/generate-package-assets.py` pass cleanly.
- Targeted Go tests pass: `go test -count=1 ./internal/wsi18n` and `go test -count=1 ./internal/wsdashboard -run '^Test(HomeOnboarding|Onboarding|Landing|Shell|DashboardAssetSourceAssembly|CSSInfiniteAnimationBudget|WorkflowMode|WorkflowPreferSubagentWorkspaceSnapshot|Intro)'` (plus browser suite with `WS_PLAYWRIGHT_MODULE` / `PLAYWRIGHT_BROWSERS_PATH`).
- Browser state checks in `(10247)` pass with locally mocked media and condition-based waits or deterministic clocks, including non-English CC/manual switching and shell/document visibility transitions.
- Side-by-side visual capture comparison against `ai-docs/assets/mockups/261228/home-intro-video/index.html` documented in `### Result` with zero unapproved visual regressions.

### Result (aded10609e) - 2026-12-29

Home keeps its existing setup and workflow entry rules. Selecting Intro fetches the shared manifest and posters through the daemon. Only Play starts a direct Release MP4 request. The proxy validates and rewrites descriptors, refuses redirects and bounds its in-memory cache to 64 entries and 8 MiB. `SECURITY.md` documents both network boundaries. T0 Scenario Sheet row 147 covers the additive endpoints and manifest against `v0.57.1`. The merge of `d3e2e34294` preserves row 149, next number 150 and all incoming locale keys.

The site parity test checks the existing tour projection against `site/media.json` while keeping the two intended fallback URLs distinct. Home uses the existing visibility watcher, preserves the Release Notes choice and disposes the player on navigation. It limits captions to the active dub's tracks and keeps the video strip horizontal even at narrow widths. All 36 Intro keys and placeholders match across 11 locales.

**Verification on the merged branch**

- `node --test scripts/test-werkschaft-release-data.mjs` passed 66/66 including all four dubs and 17 tracks.
- The frontend build produced 109 bundles. The two size flags were for unchanged entries `gallery-scenery.mjs` and `remote-chat.mjs`. `npm run --prefix agents-plugin-tool/frontend verify` passed in 102.51 s with 5,711 unit, 5,560 dashboard and 322 whiteboard tests plus typecheck and contract checks. The three Chromium cases excluded by the pure Node runner passed separately. Package asset generation and `--check` passed.
- The focused dashboard suite passed 45 top-level tests, localization passed 42 and test utilities passed 3. CSS collision and animation, script metadata, browser tags, Playwright resolution, Windows static guards and Go/JS wait ratchets passed. No new baselines, raw sleeps or `:has()` selectors. `GOMAXPROCS=2 go test -race -count=5 -run '^TestIntro' ./internal/wsdashboard` passed all 95 executions. `go vet ./...` passed for Darwin, Linux and Windows.
- Headless `-tags browser` with required frontend assets and skips disabled passed 51/51 top-level tests. The offline iframe scenario recorded zero Intro requests on ordinary setup, one intercepted MP4 after Play, native fullscreen with focus return, visibility, keyboard, caption switching, retry, cancellation and Release Notes restoration. Tests used local media and no live Pages or Releases requests.

**Visual comparison**

Compared the six Korean `intro-{ready,loading,error}-{dark,light}.png` captures with the corresponding `reference-*` captures of `ai-docs/assets/mockups/261228/home-intro-video/index.html` side by side at 1440 × 920. All six matched the approved composition, controls, single-video strip suppression and collapsed Release Notes. The reference harness mapped `./assets/werkschaft-tour-{ko,en,ja,zh-Hans}.jpg` to the same filenames in `site/posters/`. The real shell retains its workflow controls, progress and version badge. Its shorter stage scales the skeleton and the selected dub determines the caption selector width. The German checks also covered 1024, 760 and 480 px. At 480 px the dock leaves just 116 px for the player. Intro controls, cards and setup text fit there. The existing shared workflow bar still clips below the desktop minimum.
