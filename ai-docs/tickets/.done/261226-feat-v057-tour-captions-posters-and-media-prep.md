---
title: "v0.57.0 투어 자막(WebVTT)·포스터·CC 가독성·메타·검증 스크립트 준비"
related:
  261226-feat-v057-site-simplification-readme-and-motion-template: builds on landed site/media-data.js contract and site verification scripts
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: 88814bba2d040b15
sage-review-completeness-reviewed: 88814bba2d040b15
promoted: 2026-12-26
completed: 2026-12-26
---

# v0.57.0 Tour Captions (WebVTT), Posters, CC Readability, Meta, and Media Prep

## Background

Landed ticket `261226-feat-v057-site-simplification-readme-and-motion-template` simplified `site/index.html` and introduced `site/media-data.js` + `site/tour.js` with `src: null` placeholders for the four narrated tour languages (`en`, `ko`, `ja`, `zh-Hans`). All four tour MP4 masters are approved and staged locally, and live GitHub Releases streaming preflight passed on both headless Chromium and macOS Safari (`(4307)=ok`). Auditing `site/landing.css`, `site/styles.css`, `site/tour.js`, `site/index.html`, the eight staged WebVTT files, `scripts/test-werkschaft-release-data.mjs`, `scripts/verify-werkschaft-site.mjs`, and `.github/workflows/pages.yml` surfaced five gaps to close ahead of the `v0.57.0` release cut:

1. **Same-origin WebVTT captions required:** Live header probes on `release-assets.githubusercontent.com` confirmed `Access-Control-Allow-Origin` is absent, and `site/tour.js` does not set `video.crossorigin`. Cross-origin `.vtt` tracks on GitHub Releases would fail CORS, so same-origin `site/captions/*.vtt` files are required.
2. **Missing localized posters:** None of the four languages has a poster thumbnail (`poster: null`), leaving a blank player frame before metadata load.
3. **Web CC readability regressions (observed in macOS Safari probe `(4307)=ok`):**
   - `site/landing.css`, `site/styles.css`, and `site/tour.js` define zero `::cue` rules, yielding poor contrast over Act 1's light cream frames (`#f6f4ef`).
   - The four MP4 masters embed `mov_text` (`tx3g`) tracks for offline QuickTime/VLC playback, while `site/tour.js` appends external `<track>` WebVTT nodes without suppressing in-band `video.textTracks`. In WebKit/Safari, in-band `mov_text` tracks completely ignore CSS `::cue` and render via the macOS default translucent gray overlay.
   - Measuring all eight staged `.vtt` files showed seven already meet broadcast line-length bounds (CJK max 29–34 chars, EN max 41–45 chars), whereas `werkschaft-tour-en-ko.vtt` (Korean captions on the English video) has zero line breaks: 62/62 single-line cues, max 90 chars, p90 66 chars, and 34 cues exceeding 32 chars.
4. **Stale five-harness meta tags:** `site/index.html` `meta[name="description"]` and `meta[property="og:description"]` still state "Claude Code and Codex" instead of all five documented harnesses (Claude Code, Codex, Antigravity, Pi, and built-in Werk).
5. **Published-`src` verifier 204 race:** `scripts/verify-werkschaft-site.mjs` stubs published HTTPS `entry.src` URLs with an immediate HTTP `204` before checking `tourState(page)`, creating a race where `tour.js` can switch to the error placeholder before published-player assertions finish. The stub is also registered only after `page.goto`, while `site/tour.js` mounts the page-language video during load, so that first published MP4 request goes out live and unstubbed (`scripts/verify-werkschaft-site.mjs#L121-L137`).

## Decisions

- **(4281)=ok / (4299)=ok — Approved four-language tour masters:** Canonical release assets come from the four approved renders in `gauze-zookeeper-poise` (`en` v1.3.1 Daniel 278s, `ko` v2 Gemini 3.8 Flash Aoede 373s, `ja` v1 Lily 359s, `zh-Hans` v1 Lily 329s).
- **(4293)=a / (4302)=a / (4307)=ok — GitHub Releases HTTPS MP4 delivery confirmed:** Tour MP4 binaries (~203.7 MB total) stay outside Git and are served via GitHub Releases HTTPS `<video>` URLs populated at release cut (verified live on Chromium 159 headless and macOS Safari including 2:00 seek; `Accept-Ranges: bytes`, 302->206, ACAO absent).
  - *Rejected:* YouTube embed (ad risk on public launch); Cloudflare R2 migration (unnecessary after Safari PASS).
- **(4301)=a — Ship same-origin captions, localized posters, meta sync, and verifier race fix ahead of cut:** Land the 8 WebVTT files under `site/captions/`, 4 localized 1280x720 poster JPEGs under `site/posters/`, five-harness meta updates in `site/index.html`, and deterministic published-`src` verification in `scripts/verify-werkschaft-site.mjs`, while keeping `src: null` in `site/media-data.js` until the `v0.57.0` release MP4s are uploaded.
  - *Rejected:* Hosting `.vtt` files on GitHub Releases (blocked by missing ACAO CORS header); relying on MP4-embedded `mov_text` for web playback.
- **(4304)=ok — Ticket placement and staging source:** Standalone ticket `261226-feat-v057-tour-captions-posters-and-media-prep` sources the verified static assets from `/Users/kang-sw/.ws-worktrees/devenv/gauze-zookeeper-poise/ai-docs/paged/261225-werkschaft-docs-tour/release-v0.57.0-staging/site-assets/` (with `werkschaft-tour-en-ko.vtt` re-wrapped/split per `(4308)=a`).
- **(4305)=ok — Pre-populate `poster`, `durationSec`, and same-origin `tracks` in `site/media-data.js` while keeping `src: null`:** Verified compatible with `site/tour.js` (`renderStage` shows the coming-soon placeholder whenever `src` is empty), enabling immediate CI verification of all 12 static assets and shrinking the release-cut diff to only the four `src` URLs.
  - *Rejected:* Leaving `poster: null`, `durationSec: null`, and `tracks: []` until release cut.
- **(4306)=a — Promote to `ready/` immediately:** Land all static site assets, CC polish, meta sync, and verifier fixes on `develop` ahead of the `v0.57.0` release cut.
  - *Rejected:* Parking the ticket in `todo/`.
- **(4308)=a — Fold three web CC readability fixes into this ticket without re-muxing any MP4:**
  1. Add high-contrast `video.tour-video::cue` rules to `site/landing.css` (dark near-opaque pill `rgba(15, 23, 42, 0.88)`, `#ffffff` text, crisp sans font stack, legible size/line-height/text-shadow for bright Act 1 cream frames).
  2. Suppress in-band `mov_text` (`tx3g`) tracks in `site/tour.js` by setting `mode = 'disabled'` on any `video.textTracks` entry not backed by a DOM `<track>` element (on `loadedmetadata`, on `video.textTracks` `addtrack`, and after `fill()` appends `<track>` elements), ensuring Safari displays our CSS-styled same-origin WebVTT tracks without touching offline MP4 `mov_text` streams.
  3. Re-wrap and split `site/captions/werkschaft-tour-en-ko.vtt` into balanced 2-line Korean cues (targeting <=30 chars/line, hard ceiling <=34 chars/line, splitting 60–90 char marathon cues across contiguous non-overlapping timestamps without changing wording or meaning), keeping the other 7 `.vtt` files byte-identical to staging.
  - *Rejected:* Deferring CC readability to a separate follow-up ticket (`(4308)` option b); re-muxing `werkschaft-tour-en.mp4` (`(4308)` option c, rejected to keep all four staged MP4 binaries and SHA-256 checksums unchanged); replacing native `<track>` with a custom JS DOM overlay (breaks native Safari fullscreen captions).
- **Compatibility tier — T0 (transparent):** Static public GitHub Pages site assets (`site/`) and repo verification scripts (`scripts/`) only. No MCP tool, `/mcp` hello, persistent store, tracker event, or config/rsrc manifest surface changes.

## Constraints

- **No broken pre-cut URLs:** `site/media-data.js` MUST keep `src: null` for all four languages in this ticket; populating live GitHub Releases `src` URLs happens only at the `v0.57.0` release cut after uploading the MP4 binaries.
- **No MP4 binaries in Git and zero MP4 re-muxing:** Never commit `.mp4`, `.srt`, or raw audio files, and do not modify any staged MP4 binary. Only the 8 UTF-8 `.vtt` files and 4 optimized 1280x720 progressive `.jpg` posters enter `site/`.
- **Exact parity vs intentional `en-ko.vtt` wrap:** 11 of the 12 copied files (the 7 `.vtt` files other than `werkschaft-tour-en-ko.vtt`, plus all 4 `.jpg` posters) MUST match `SITE_ASSETS_SHA256SUMS.txt` byte-for-byte. Only `site/captions/werkschaft-tour-en-ko.vtt` is intentionally re-wrapped/split from staging source per `(4308)=a`, and MUST satisfy: valid `WEBVTT` header, zero cue settings or `STYLE` blocks, strictly monotonic non-overlapping cue intervals (`start < end`) within `00:04:37.933`, preserved Korean text content, at most 2 text lines per cue, target <=30 chars/line, hard ceiling <=34 chars/line.
- **Listener hygiene and Safari WebKit boundary in `site/tour.js`:** Attach `loadedmetadata` and `video.textTracks` `addtrack` listeners once when creating `<video>` in `mountVideo()` (guarded when `video.textTracks` or `addEventListener` is absent) so language switching via `fill()` never leaks duplicate listeners, and never disable DOM `<track>` WebVTT tracks. Native WebKit caveat (accepted): macOS Accessibility caption settings still override `::cue` if the user explicitly disables "Allow video to override".
- **Pages artifact coverage:** `.github/workflows/pages.yml` uploads the entire `site/` directory recursively (`actions/upload-pages-artifact@v5`, `path: site`), so `site/captions/` and `site/posters/` deploy automatically without workflow edits.
- **Unified test waits:** `scripts/verify-werkschaft-site.mjs` must use deterministic promise-gated route control and condition-based Playwright waits (no `waitForTimeout` / arbitrary sleep calls), per `ai-docs/manuals/testing.md` and `ai-docs/manuals/frontend-authoring.md`.
- **Headless browser rule:** Never launch windowed/headful Chromium on Home Mac; run `scripts/verify-werkschaft-site.mjs` strictly headless.
- **Deferred out of scope:** Uploading the 4 canonical MP4s + `werkschaft-tour-SHA256SUMS.txt` to GitHub Releases and populating the four live HTTPS `src` URLs in `site/media-data.js` (deferred to the `v0.57.0` release cut).

## Prior Decisions

- 261226-feat-v057-site-simplification-readme-and-motion-template (2026-12-26, Decisions): "Host the four rendered 1080p tour MP4s (EN, KO, JA, ZH-Hans; ~46–54 MB each, ~203 MB total) as **GitHub Releases assets** (never committed into git or GitHub Pages)." — bearing: supports
- d786ec5f5b (2026-12-26, commit): "Caption tracks should be same-origin VTT: cross-origin <track> needs CORS, which GitHub release download redirects do not guarantee." — bearing: supports
- a903a0ba31 (2026-12-26, commit): "The verifier branches on valid HTTPS media and stubs published MP4 requests while retaining placeholder assertions for pending or invalid sources" — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | site/captions (8 new), site/posters (4 new), site/media-data.js, site/tour.js, site/landing.css, site/index.html, scripts/test-werkschaft-release-data.mjs, scripts/verify-werkschaft-site.mjs |
| scope.surface | public-interface | public GitHub Pages site; window.WS_MEDIA values change, its shape does not |
| scope.new_public_symbol | no | the text-track helper stays inside the site/tour.js IIFE |
| scope.new_type_contract | no | poster, durationSec and tracks fields already exist in site/media-data.js and WsTour.normalize |
| scope.test_surface | existing | scripts/test-werkschaft-release-data.mjs (17 tests, run by pages.yml) and scripts/verify-werkschaft-site.mjs (run by hand, not in pages.yml) |
| complexity.reuse_points | confirmed | normalizeTracks, fill and mountVideo in site/tour.js; assertTourConsumerRoundTrip; the landing-media-fixture block in the verifier |
| complexity.side_effect_risk | moderate | the player lifecycle in site/tour.js gains listeners across language swaps and teardown |
| risk.correctness | moderate | Korean cue re-timing plus asynchronous in-band text-track suppression |
| risk.fit | low | fills fields the landed manifest contract already defines; src null keeps the placeholder path |
| risk.test | moderate | the published-src branch needs a gated route, and headless Chromium cannot prove WebKit in-band track behaviour |
| risk.security_or_contract | low | static same-origin assets; no new external host, token or MCP surface |

## Phases

### Phase 1: Install tour captions & posters, apply web CC readability fixes, sync meta, and harden verification

1. **Install verified same-origin captions and posters into `site/`:**
   From `/Users/kang-sw/.ws-worktrees/devenv/gauze-zookeeper-poise/ai-docs/paged/261225-werkschaft-docs-tour/release-v0.57.0-staging/site-assets/` (checksum manifest `site-assets/SITE_ASSETS_SHA256SUMS.txt`, captions in `site-assets/captions/`, posters in `site-assets/posters/`):
   - Copy these 7 WebVTT files byte-identically into `site/captions/` (matching `SITE_ASSETS_SHA256SUMS.txt`):
     - `werkschaft-tour-en-en.vtt` (6,807 B, 88 cues, sha256 `873d632fddc248a306073336c213a4aafa646c1536d9f73817ee42d09cf11ff5`)
     - `werkschaft-tour-ko-ko.vtt` (8,940 B, 101 cues, sha256 `e1ff914f57276bf4105fac937e999690ac033755e4f5845e43bba2b5c6e3a862`)
     - `werkschaft-tour-ko-en.vtt` (7,241 B, 102 cues, sha256 `98f1afa2aa283d423bdec8ae2f6a30c4731adb439e942a2390f92ab2825b3816`)
     - `werkschaft-tour-ja-ja.vtt` (9,849 B, 118 cues, sha256 `f53e15d6f627a3c2d4a0995540688388e2e78655210b95788f33acc274a1f460`)
     - `werkschaft-tour-ja-en.vtt` (7,737 B, 118 cues, sha256 `9f6ecc924b576d4a29132c6b4b83551fde1eb35e20cedfe74847107e4303ffba`)
     - `werkschaft-tour-zh-Hans-zh-Hans.vtt` (7,570 B, 98 cues, sha256 `d2df1b3d6b9779b43a98e5eb7846701a3af2d94039025654935e85a8ae2f214f`)
     - `werkschaft-tour-zh-Hans-en.vtt` (6,776 B, 87 cues, sha256 `47fa0441b2356adf2d9d60437b6601d5ad9bbbca12681d79f026b31e74eb663d`)
   - Produce `site/captions/werkschaft-tour-en-ko.vtt` from staging `site-assets/captions/werkschaft-tour-en-ko.vtt` (source sha256 `eda7e9ac780c19240ed2dc5b878f7cc2b46f18229d9c7844e2a0129c6b988c10`) by wrapping cues on natural Korean phrase boundaries into max 2 lines per cue (target <=30 chars/line, hard ceiling <=34 chars/line) and splitting long 60–90-char marathon cues across contiguous non-overlapping timestamps within the original cue span without dropping or altering Korean wording.
   - Copy these 4 progressive 1280x720 JPEGs byte-identically into `site/posters/` (matching `SITE_ASSETS_SHA256SUMS.txt`):
     - `werkschaft-tour-en.jpg` (45,187 B, sha256 `f32de0e6b332ac20408aa0cc591858f9305e8e1a3a96682e429da3c8f84990ec`)
     - `werkschaft-tour-ko.jpg` (44,340 B, sha256 `0836df5c1110ad1beff11ce0df6139dc42ee1d7072ccbfaae0b228bb517e5b6c`)
     - `werkschaft-tour-ja.jpg` (45,021 B, sha256 `cb73a32d0048217f54ab6a80448c91106569c36c0466feeaf5b461b51ba0b62d`)
     - `werkschaft-tour-zh-Hans.jpg` (44,052 B, sha256 `5e0135aa99ac03e08c8186220a1a1e8a0056eaea75507cc42ecd3cd8f0205fe4`)

2. **Wire `poster`, `durationSec`, and same-origin `tracks` in `site/media-data.js` (keep `src: null`):**
   Update `window.WS_MEDIA.tour.languages` to this exact literal contract (and note in the top file comment that WebVTT tracks MUST be same-origin `./captions/*.vtt` because `site/tour.js` does not set `video.crossorigin` and GitHub Releases assets omit `Access-Control-Allow-Origin`):

   ```js
   window.WS_MEDIA = {
     tour: {
       fallbackUrl: 'https://github.com/kang-sw/werkschaft/releases/latest',
       defaultLang: 'en',
       languages: [
         {
           key: 'en',
           label: 'English',
           htmlLang: 'en',
           src: null,
           type: 'video/mp4',
           poster: './posters/werkschaft-tour-en.jpg',
           durationSec: 278,
           tracks: [
             { src: './captions/werkschaft-tour-en-en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', default: true },
             { src: './captions/werkschaft-tour-en-ko.vtt', srclang: 'ko', label: '한국어', kind: 'subtitles', default: false }
           ]
         },
         {
           key: 'ko',
           label: '한국어',
           htmlLang: 'ko',
           src: null,
           type: 'video/mp4',
           poster: './posters/werkschaft-tour-ko.jpg',
           durationSec: 373,
           tracks: [
             { src: './captions/werkschaft-tour-ko-ko.vtt', srclang: 'ko', label: '한국어', kind: 'subtitles', default: true },
             { src: './captions/werkschaft-tour-ko-en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', default: false }
           ]
         },
         {
           key: 'ja',
           label: '日本語',
           htmlLang: 'ja',
           src: null,
           type: 'video/mp4',
           poster: './posters/werkschaft-tour-ja.jpg',
           durationSec: 359,
           tracks: [
             { src: './captions/werkschaft-tour-ja-ja.vtt', srclang: 'ja', label: '日本語', kind: 'subtitles', default: true },
             { src: './captions/werkschaft-tour-ja-en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', default: false }
           ]
         },
         {
           key: 'zh-Hans',
           label: '简体中文',
           htmlLang: 'zh-Hans',
           src: null,
           type: 'video/mp4',
           poster: './posters/werkschaft-tour-zh-Hans.jpg',
           durationSec: 329,
           tracks: [
             { src: './captions/werkschaft-tour-zh-Hans-zh-Hans.vtt', srclang: 'zh-Hans', label: '简体中文', kind: 'subtitles', default: true },
             { src: './captions/werkschaft-tour-zh-Hans-en.vtt', srclang: 'en', label: 'English', kind: 'subtitles', default: false }
           ]
         }
       ]
     }
   };
   ```

3. **Add high-contrast WebVTT caption styling in `site/landing.css`:**
   Add `video.tour-video::cue` rules using a dark near-opaque surface (`background-color: rgba(15, 23, 42, 0.88)`), pure white text (`color: #ffffff`), clean sans-serif font stack covering Latin/KO/JA/ZH, balanced font size and line-height, and subtle text shadow so WebVTT subtitles stay crisp over bright Act 1 cream frames (`#f6f4ef`) across Chromium, Safari, and Firefox.

4. **Suppress Safari in-band `mov_text` tracks in `site/tour.js`:**
   Add a helper (e.g., `disableInBandTracks(el)`) that collects the `TextTrack` objects referenced by current DOM `el.querySelectorAll('track')` nodes (`trackEl.track`) and sets `tt.mode = 'disabled'` on any `el.textTracks` entry not in that DOM set. Bind it once inside `mountVideo()` on `loadedmetadata` and (when supported) `video.textTracks.addEventListener('addtrack', ...)`, and invoke it after `fill()` appends `<track>` elements, leaving DOM WebVTT `<track>` elements untouched. Headless Chromium cannot prove the Safari behavior; state that limit in the phase Result.

5. **Sync five-harness meta descriptions in `site/index.html`:**
   Update `meta[name="description"]` and `meta[property="og:description"]` in `site/index.html` to reflect all five harnesses documented in `README.md` (Claude Code, Codex, Antigravity, Pi, and built-in Werk) instead of only "Claude Code and Codex", preserving `<title>`, hero copy, i18n keys, and script loading order.

6. **Harden `scripts/test-werkschaft-release-data.mjs`:**
   - Extend the shipped `site/media-data.js` round-trip test to verify `htmlLang`, `type`, `durationSec`, `poster`, and full `tracks` metadata (`src`, `srclang`, `label`, `kind`, `isDefault`).
   - Verify every local `./...` `poster` and `tracks[].src` exists under `site/`, posters are non-empty, and all 8 `.vtt` files satisfy WebVTT structure checks: `WEBVTT` header, valid monotonic non-overlapping cue timestamps, non-empty cue text, max 2 text lines per cue, and line-length bounds (<=34 chars for CJK tracks, <=45 chars for EN tracks). Every line-length bound in this ticket counts Unicode code points per line, including spaces and punctuation.
   - Verify `site/landing.css` declares `video.tour-video::cue` high-contrast styling.
   - Add a focused unit check verifying `site/tour.js` disables non-DOM in-band `textTracks` entries on `loadedmetadata`/`addtrack` without disabling DOM `<track>` entries or leaking listeners across language switches.
   - Keep the existing in-memory release-cut test substituting an HTTPS `v0.57.0` URL for `src: null` and asserting full round-trip parity with the real pre-populated posters and tracks.

7. **Fix published-`src` 204 stub race in `scripts/verify-werkschaft-site.mjs`:**
   - **Routes and navigation:** Register the published-`src` routes before `page.goto`, because `site/tour.js` mounts the page-language video during load and a click on the already-current language returns early (`site/tour.js#L217-L221`). A gated request stays in flight, so pages with a published `src` must not navigate with `waitUntil: 'networkidle'` or `'load'`; use `domcontentloaded` or `commit`, then wait for the mounted `<video>`.
   - **Gates:** Give each language its own gate. Hold its HTTP `204` until that language's player, `<source>`, poster, `<track>` and attribute assertions complete, then release it and assert the intentional load-error placeholder transition through condition-based waiting (zero sleeps).
   - **Published fixture on the same path:** The shipped manifest keeps `src: null`, so its published branch never runs in this ticket. Substitute HTTPS `src` URLs into the shipped manifest in memory (through a `**/media-data.js` route, as `landing-media-fixture-*` does) and run it through the same code path as the shipped-manifest loop, so a gating fault fails now rather than at the release cut.
   - **Static assets and CSS:** Request all 8 captions and 4 posters directly from the local server and assert HTTP 200, because browsers do not fetch `default: false` tracks on mount. Add `.vtt` and `.jpg` to the verifier's `mime` map, and assert that the `.tour-video::cue` CSS is loaded.
   - **Other landing visits:** Stub published `src` URLs in every other scenario that loads `index.html` with the shipped manifest (for example `docs-redirect`), so no run requests live MP4s after the release cut.

8. **Verification boundary:**
   - `node --check` passes when run once per file for `site/media-data.js`, `site/tour.js`, `scripts/test-werkschaft-release-data.mjs`, and `scripts/verify-werkschaft-site.mjs` (a single multi-file invocation checks only the first file).
   - `node --test scripts/test-werkschaft-release-data.mjs` passes 100%.
   - Headless Playwright `scripts/verify-werkschaft-site.mjs` passes 100% with zero console errors, zero HTTP >= 400 responses, and zero horizontal overflow (including published-`src` fixture verification).
   - `shasum -a 256` confirms 11/11 byte-identical parity against `SITE_ASSETS_SHA256SUMS.txt` (7 unchanged `.vtt` + 4 `.jpg` posters), and `site/captions/werkschaft-tour-en-ko.vtt` passes cue monotonicity, max-2-line, and <=34 char/line checks with preserved Korean content.

### Result (9df27af8fb) - 2026-12-26

Commits: `d915a06cb9` (captions, posters, manifest, meta), `4a7e3e12ec` (en-ko captions), `4efd2f971c` (caption styling, in-band track suppression), `27de39ba2f` (unit tests), `9df27af8fb` (landing verifier).

**What landed**
- 8 WebVTT captions and 4 posters under `site/`, with `poster`, `durationSec` and `tracks` filled in `site/media-data.js`. Every `src` stays `null` until the release cut.
- `werkschaft-tour-en-ko.vtt` wrapped at phrase boundaries and split from 62 to 98 cues, keeping the source wording and time spans.
- `video.tour-video::cue` styling in `site/landing.css`, with a `:lang(zh-Hans)` font override.
- `site/tour.js` disables text tracks that do not belong to a DOM `<track>`, on `loadedmetadata`, on `addtrack` and after each `fill()`.
- Both meta descriptions in `site/index.html` name all five harnesses. Hero copy is unchanged.
- `scripts/verify-werkschaft-site.mjs` holds each language's 204 until its player checks finish, and runs a published-`src` copy of the shipped manifest through the same loop.

**Verification on `9df27af8fb`**
- `node --check`, once per file: 4/4 pass.
- `node --test scripts/test-werkschaft-release-data.mjs`: 24/24 pass.
- Headless `scripts/verify-werkschaft-site.mjs`: 80/80 rendered states pass; 8 captions and 4 posters return HTTP 200.
- SHA-256 against `SITE_ASSETS_SHA256SUMS.txt`: 11/11 match (7 captions, 4 posters).
- en-ko captions: at most 30 code points per line and 2 lines per cue, monotonic without overlap, last cue ends at 276.747 s (limit 277.933 s).
- `TestJSTestwaitRatchet` and `git diff --check`: pass.

**Review:** full, one round, over `5fd138dc1b..9df27af8fb`. Correctness, fit, test and performance reviewers (large, read-only) were all clean with no escalation. Seven Minor reports covering six distinct points were left open, because fixing them would move the reviewed code head:
- `site/landing.css:112`: Korean fonts precede Japanese ones in the cue font stack, so Japanese captions on Windows may mix fonts (inferred, not measured; reported twice).
- `scripts/test-werkschaft-release-data.mjs:49`: the round trip fails if a later manifest uses `durationSec: null`, which `site/media-data.js` documents as valid. `pages.yml` runs this script before deploying.
- `scripts/test-werkschaft-release-data.mjs:611`: the no-`addtrack` case does not assert that the in-band track ends up disabled.
- `scripts/test-werkschaft-release-data.mjs:392`: loads the manifest inline instead of through `shippedTour()`.
- `scripts/verify-werkschaft-site.mjs:452`: the comment states a cause for a `networkidle` timeout that was seen once and not reproduced. That wait is now `load`.
- `scripts/verify-werkschaft-site.mjs:294`: stray blank line.

**Not proven: Safari.** Headless Chromium cannot prove how real Safari WebKit handles the in-band `mov_text` track. The unit test covers the suppression logic with a fake DOM only. At the release cut, once `src` is live, check in Safari that only the WebVTT captions show, that the default track shows on load and after a language switch, and that no in-band track reappears.
