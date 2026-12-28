---
title: "공홈 투어 영상 플레이바 자동 숨김 · 11개 언어 CC 자막 및 콤팩트 선택기"
related:
  261226-feat-v057-tour-captions-posters-and-media-prep: prior art
  261227-feat-v057-site-dark-cockpit-rework-and-en-4lang-subs: landed player, caption overlay, and native fullscreen predecessor
sage-review-design: completed
sage-review-completeness: completed
sage-review-design-reviewed: fa02164815d210a2
sage-review-completeness-reviewed: fa02164815d210a2
promoted: 2026-12-28
completed: 2026-12-28
---

# Public Site Tour Player Auto-Hide Playbar & 11-Locale CC Captions

## Background

Two related public-site tour video gaps were surfaced on `site/` (the Werkschaft landing page player built from `site/tour.js`, `site/landing.css`, `site/media-data.js`, and `site/captions/`):
1. **Bottom playbar never auto-hides:** `.tour-controls` (`site/tour.js:248-259`, `site/landing.css:318-364`) stays permanently visible over the video frame during playback (CSS dimensions imply about 68px desktop / 60px at `<=600px`; rendered obstruction percentages have not been measured). `site/tour.js` currently has no idle timer or pointer/touch/focus/seeking visibility handlers.
2. **English tour video lacks 7 of 11 Werkschaft locale CC tracks, and the top CC button strip does not scale to 11 languages:** Werkschaft supports 11 locales (`agents-plugin-tool/internal/wsi18n/tables/`: `en, ko, ja, zh-Hans, zh-Hant, es, fr, de, pt-BR, ru, it`), but the English tour video in `site/media-data.js` currently ships only 4 VTT tracks (`en, ko, ja, zh-Hans`; total 10 VTT files across all 4 dubs), missing `zh-Hant, es, fr, de, pt-BR, ru, it`. Furthermore, `site/tour.js:244-246` renders a top `.tour-cc-strip` button row inside `.tour-bar-top` alongside an already-existing `select.tour-cc` dropdown in `.tour-controls` (`site/tour.js:255-257`). Growing `.tour-cc-strip` to 12 buttons (`Off` + 11 locales) wraps into 2–3 rows, risking vertical clipping inside `.choreo-sticky` (`100vh`, `overflow: clip`, `site/landing.css:20-25,162`) and bloating the mobile header.

## Decisions

- **(10175)=a (Office `(10149)=a`) — Auto-hide bottom playbar on BOTH fullscreen and inline playback:**
  - Automatically hide `.tour-controls` after 2.5 seconds of idle time while playing in both fullscreen and inline playback, resolving both desktop fullscreen (~17%) and mobile inline (~30%) vertical obstruction.
  - Keep `.tour-controls` continuously visible whenever the video is paused, while seeking, or while the CC picker is open/active.
  - *Rejected:* Option B (fullscreen-only auto-hide, leaving mobile inline playback permanently obstructed).

- **(10176)=a (Office `(10150)=a`) — Land on `develop` and ship with `v0.57.2`:**
  - Merge onto `develop` and publish with the next regular release (`v0.57.2`), keeping `main` strictly release-only (`pages.yml:18-28` deploys on `main` push).
  - *Rejected:* Option B (immediate `site/`-only cherry-pick to `main` ahead of release).

- **(10173)=a (Office `(10156)=a`) — Keep top bar to 4 dubbing buttons and consolidate 11-locale CC into a compact dropdown:**
  - Keep `.tour-bar-top` clean with only the 4 dubbing language switcher buttons (`en, ko, ja, zh-Hans`), removing multi-row CC button sprawl so desktop sticky stage height and mobile header height stay bounded.
  - Provide all 11 Werkschaft locales + `Off` through a compact CC dropdown selector (consolidated into bottom-bar `select.tour-cc` per `(10191)=ok`).
  - *Rejected:* Option B (keeping a 12-button CC strip and expanding the sticky stage height budget).

- **(10174)=a (Office `(10157)=a`) — Ship 7 missing English tour VTTs + UI/verification + video pipeline 11-locale default rule:**
  - Add the 7 missing VTT caption tracks (`zh-Hant, es, fr, de, pt-BR, ru, it`) for the English tour video in `site/captions/` and register them with native labels in `site/media-data.js`.
  - Update site release/verification tests (`scripts/test-werkschaft-release-data.mjs`, `scripts/verify-werkschaft-site.mjs`).
  - Document the standing rule **"English videos generate 11-locale CC by default"** in `ai-docs/paged-templates/motion-graphics/video-pipeline.md` (preserving `(10114)=a`: `ai-docs/paged-templates/motion-graphics/template.md` stays 100% self-contained and untouched).
  - *Rejected:* Option B (adding the 7 VTTs and site UI/tests without updating the video pipeline doc).

- **(10189)=ok (announced) — Ticket stem, placement, release target, and compatibility posture:**
  - Stem `261228-feat-site-tour-player-autohide-and-11-locale-cc`, standalone actionable `feat` ticket (`todo/` draft → `ready/` promotion for `v0.57.2`).
  - Touches public static `site/`, `ai-docs/paged-templates/motion-graphics/video-pipeline.md`, and `scripts/` verification tests only — zero MCP/daemon/store/manifest compatibility surface (no compat ledger row required). `ai-docs/paged-templates/motion-graphics/template.md` stays untouched per `(10114)=a`.

- **(10190)=ok (technical) — Combine auto-hide (Phase 1) and 11-locale CC + selector + pipeline doc (Phase 2) into one two-phase ticket:**
  - Both workstreams edit the same 4 files (`site/tour.js`, `site/landing.css`, `scripts/test-werkschaft-release-data.mjs`, `scripts/verify-werkschaft-site.mjs`) and directly interact because an open CC picker must pin the auto-hiding bottom playbar visible; serializing them as two sequential phases in one ticket avoids merge conflicts and duplicated test churn.
  - *Rejected:* Splitting into two separate tickets.

- **(10191)=ok (technical) — Remove top `.tour-cc-strip` and reuse existing bottom-bar `select.tour-cc`:**
  - Delete `.tour-cc-strip` (`site/tour.js:244-246`) and retain the synced `select.tour-cc` inside `.tour-controls` (`site/tour.js:255-257`), keeping `.tour-bar-top` strictly to the 4 dubbing buttons with zero added header height and zero duplicate CC selectors, while pinning `.tour-controls` open via `pointerdown`/`focus`/`change`/`blur` while the native `<select>` is engaged.
  - *Rejected:* Adding a second CC dropdown in `.tour-bar-top`.

- **(10192)=ok (technical) — Touch first-tap reveals hidden playbar without pausing; opacity/transform hide with downward caption shift; native iOS fullscreen boundary:**
  - On touch/coarse pointers when `.tour-controls` is hidden during playback, the first tap on `<video>` reveals controls and resets the 2.5s idle timer without toggling pause (second tap while visible toggles play/pause; desktop `pointermove` reveals controls so desktop click retains play/pause toggle).
  - Hide `.tour-controls` via CSS opacity/visibility/pointer-events (not `display: none`) and smoothly shift `.tour-caption-box` downward into the reclaimed bottom area; clear the idle timer inside `dispose`.
  - Document that iOS Safari native fullscreen (`video.webkitEnterFullscreen()`, `site/tour.js:307-322`) uses native iOS controls/captions (auto-hide applies to inline on iOS and both inline+fullscreen everywhere container fullscreen runs).

- **(10193)=ok (technical) — Web-VTT-only retroactive delivery for v0.57.1 English MP4 + `zh-Hant` font and 7-locale line bounds:**
  - Ship the 7 new English-tour caption tracks as web VTTs (`site/captions/werkschaft-tour-en-{zh-Hant,es,fr,de,pt-BR,ru,it}.vtt`, moving total VTT count from 10 to 17) without remuxing or re-uploading the already-published `v0.57.1` MP4.
  - Add a dedicated `zh-Hant` font rule in `site/landing.css` (Latin/Cyrillic inherit), set line-length bounds (`zh-Hant`: 34 chars; `es, fr, de, pt-BR, ru, it`: 45 chars), align end-timestamp checks with `en-en`, and document in `video-pipeline.md` that future English video builds generate all 11 locale VTTs by default while distinguishing embedded `mov_text` vs retroactive web-only VTTs.

- **(10194)=a (policy) — Promote to `ready/` immediately for `v0.57.2` execution via Home Main:**
  - Promote `261228-feat-site-tour-player-autohide-and-11-locale-cc` to `ready/` immediately for `v0.57.2` execution via Home Main.
  - *Rejected:* Option B (parking in `todo/` backlog).

- **(10221) — Keyboard reachability (auto-confirmed technical; design/completeness autonomous finding):** Reveal hidden controls from document-level keyboard activity before Tab navigation, and keep controls visible while keyboard focus is within them. Track keyboard modality or `:focus-visible`; a pointer click leaving focus on a button must not disable idle hiding indefinitely. *Rejected:* Relying only on focus-within on `visibility: hidden` controls, or pinning on all pointer-created focus.
- **(10222) — Narrow CC selector bounds (auto-confirmed technical; design autonomous finding):** Bound the native select width for the longest label and verify every control remains inside a 360px stage. *Rejected:* Letting widest-option intrinsic sizing overflow the row.
- **(10223) — Mobile caption line verification (auto-confirmed technical; design autonomous finding):** Extend rendered two-line checks at 360px to all seven new caption tracks; adjust line breaks or per-language sizes as needed within the approved line ceilings. *Rejected:* Treating code-point limits alone as rendered-fit proof.
- **(10224) — iOS boundary documentation (auto-confirmed technical; design/completeness autonomous finding):** Put the native fullscreen boundary comment at the `site/tour.js` fullscreen branch and record the manual release-cut check in `### Result`, following predecessor decision `(4334)`. Automated phase verification proves the fake-DOM handoff branch; live native iOS rendering remains a release-cut check. *Rejected:* Leaving the documentation/evidence location unspecified.

- **(10220)=confirmed (Owner WB `(10206)=ok`, lead digest 2026-12-28) — Explicit supersession:** `supersedes 261227-feat-v057-site-dark-cockpit-rework-and-en-4lang-subs: the (4323) mockup CC button strip (built in cff469fce5) is replaced by the bottom-bar select per (10173)/(10191); the rest of the reference stands`.

## Constraints

- **No privacy/external leaks:** All new `.vtt` files must pass the privacy/installer scan in `scripts/test-werkschaft-release-data.mjs:1240-1250` and confidentiality rules (no proprietary external identifiers, no raw hosts/IPs).
- **Template self-containment (`(10114)=a`):** Do NOT edit `ai-docs/paged-templates/motion-graphics/template.md`; record the 11-locale CC rule in `ai-docs/paged-templates/motion-graphics/video-pipeline.md` only.
- **No `main` push / no Pages deploy during implementation:** Land on `develop` per `(10176)=a`; do not trigger deployment. `.github/workflows/pages.yml#L18-L37` also accepts stable tag pushes, published releases, completion of the release workflow, and manual dispatch; `develop` pushes are not a trigger. This corrects the trigger shorthand in `(10176)` without changing its confirmed landing/release decision.
- **Playwright/JS wait discipline (`ai-docs/manuals/testing.md`):** Use condition-based waits or deterministic timer control in `scripts/test-werkschaft-release-data.mjs` and `scripts/verify-werkschaft-site.mjs` (no arbitrary flaky sleeps).

## Prior Art

- `site/tour.js`, `site/landing.css`, `site/media-data.js`, `site/index.html:131-146`: existing custom tour player, 4 dubs (`en, ko, ja, zh-Hans`), 10 VTTs under `site/captions/`.
- `agents-plugin-tool/internal/wsi18n/tables/`: canonical 11 Werkschaft locales (`en, ko, ja, zh-Hans, zh-Hant, es, fr, de, pt-BR, ru, it`).
- `scripts/test-werkschaft-release-data.mjs` (run in CI at `.github/workflows/pages.yml:123`) & `scripts/verify-werkschaft-site.mjs` (manual Playwright verification harness).

- Current EN source has 93 cues ending at `00:04:58.593`; translated EN tracks currently have different cue counts, with final-end parity enforced by `scripts/test-werkschaft-release-data.mjs#L1343-L1360`. Existing tracks need not have identical cue segmentation.
- Reuse: `player()` source cleanup and `captions()` selection/native handoff (`site/tour.js#L146-L215`, `site/tour.js#L219-L348`); deterministic fake timers and DOM/media fixtures (`scripts/test-werkschaft-release-data.mjs#L274-L407`). Strip removal also reaches caption helper/translation, teardown, fake-DOM strip assertions, and verifier strip reads.
- Verifier command: `PLAYWRIGHT_MODULE=/absolute/path/to/node_modules/playwright node scripts/verify-werkschaft-site.mjs [scenario-regex]`; it requires ffmpeg with libvpx (`scripts/verify-werkschaft-site.mjs#L1-L5`). Existing `tour-playable-*` scenarios cover five viewport sizes and EN/KO page UI; native iOS fullscreen rendering is not proved by headless Chromium (prior ticket `261227-feat-v057-site-dark-cockpit-rework-and-en-4lang-subs`, decision `(4334)`).
- The obstruction percentages retained in confirmed decision `(10175)` are historical estimates, not measured acceptance thresholds. Four caption font rules exist at `site/landing.css#L305-L317`; the planned fifth rule is `zh-Hant`.

## Prior Decisions

- b0ba1c407c (2026-12-28, commit): "EN, JA and ZH-Hans tour MP4s deliberately stay on the immutable v0.57.1 release assets." — bearing: constrains
- 9023636ee9 (2026-12-28, commit): "Owner requested telegraphic compression + structural cleanup and settled (10114)=a (split video pipeline/gates into video-pipeline.md while keeping template.md self-contained for HTML deck authoring)." — bearing: constrains
- 261227-feat-v057-site-dark-cockpit-rework-and-en-4lang-subs (2026-12-27, commit 53f0568637): "Offline and hermetic, condition-based waits only, local Mac headless baseline." — bearing: constrains
- cff469fce5 (2026-12-27, commit): "Use keyboard-operable native range and select inputs with a matching subtitle strip." — bearing: constrains
- d915a06cb9 (2026-12-26, commit): "Tracks must stay same-origin: GitHub release assets send no Access-Control-Allow-Origin and tour.js does not set video.crossorigin." — bearing: constrains
- 27de39ba2f (2026-12-26, commit): "The VTT validator is a deliberately strict subset (no cue settings, STYLE or NOTE); line bounds count code points by track srclang." — bearing: supports
- 261226-feat-v057-tour-captions-posters-and-media-prep (2026-12-26, commit 9df27af8fb): "open() aborts and records every non-local request so no scenario can reach the live network silently." — bearing: constrains

## Route Facts

| fact | value | evidence |
|---|---|---|
| scope.span | multi-file | site/tour.js, site/landing.css, site/media-data.js, seven site/captions/ VTTs, both scripts/ verifiers, ai-docs/paged-templates/motion-graphics/video-pipeline.md; Phases 1–2 |
| scope.surface | public-interface | Public site player interactions and caption choices; site/index.html#L131-L146 and site/tour.js#L219-L348 |
| scope.new_public_symbol | no | Existing window.WsTour and window.WS_MEDIA; timer/visibility behavior stays inside site/tour.js player; site/media-data.js tracks use existing fields |
| scope.new_type_contract | no | Existing track src/srclang/label/kind/default shape at site/media-data.js#L42-L45; existing strict WebVTT subset at scripts/test-werkschaft-release-data.mjs#L1310-L1340 |
| scope.test_surface | existing | scripts/test-werkschaft-release-data.mjs and scripts/verify-werkschaft-site.mjs; .github/workflows/pages.yml#L122-L123 |
| complexity.reuse_points | confirmed | captions(), player(), cleanup[] and dispose at site/tour.js#L146-L348; fake timers at scripts/test-werkschaft-release-data.mjs#L354-L407; existing tour-playable verifier scenarios |
| complexity.side_effect_risk | moderate | Idle timers and pointer/focus/seeking listeners share source swap and dispose lifecycle; site/tour.js#L219-L224 and site/tour.js#L340-L348 |
| risk.correctness | moderate | Playback/touch first tap, seek/CC pinning, and native/container fullscreen branches interact; site/tour.js#L282-L326 and Phase 1 |
| risk.fit | moderate | Strip removal touches helper/translation/teardown and sticky header/mobile rules; site/tour.js#L146-L215 and site/landing.css#L195-L223 and site/landing.css#L374-L375 |
| risk.test | moderate | Existing assertions read the strip and require captions above visible controls; native iOS fullscreen needs separate manual rendering evidence; scripts/verify-werkschaft-site.mjs#L575-L599 and prior decision (4334) |
| risk.security_or_contract | moderate | New authored public VTT translations enter privacy scan and strict caption checks; scripts/test-werkschaft-release-data.mjs#L1237-L1249 and scripts/test-werkschaft-release-data.mjs#L1343-L1360; no MCP/daemon/store/manifest surface per (10189) |

## Phases

### Phase 1: Fullscreen & inline bottom playbar auto-hide (`site/tour.js`, `site/landing.css`)

**Goals:**
1. Implement 2.5-second idle auto-hide for `.tour-controls` during active playback in both inline and container-fullscreen modes (respecting `(10192)`):
   - Reveal controls immediately on pointer movement, focus-within, keyboard interaction, touch tap, pause, seeking, volume/seek input, or CC selector interaction.
   - Pin controls visible whenever paused, actively seeking (`pointerdown`/`input` on seek slider until release/end), or when the CC selector holds focus/interaction (`focus`/`pointerdown` until `blur`/`change`). Keep them visible during keyboard focus within any control per `(10221)`; pointer-created focus alone must not permanently pin the bar.
   - Use document-level keyboard activity to reveal the hidden bar before Tab navigation, so `visibility: hidden` does not make the controls unreachable.
   - On touch/hidden-bar first tap on `<video>`, reveal controls without pausing (desktop click keeps play/pause toggle).
   - Clear the idle timer cleanly inside `dispose` (`site/tour.js:340-348`) and on video swap/language switch.
2. Update `site/landing.css` so hiding `.tour-controls` uses smooth opacity/visibility/pointer-events transitions (zero layout collapse) and smoothly repositions `.tour-caption-box` downward into the reclaimed bottom area while keeping captions legible.
3. Add deterministic unit/DOM coverage in `scripts/test-werkschaft-release-data.mjs` and Playwright assertions in `scripts/verify-werkschaft-site.mjs` for idle hide, pause/seek/CC-picker pin-open, reveal-on-activity, and touch first-tap behavior (without breaking paused-state assertions), including Tab-after-idle reachability, keyboard-focus pinning, and idle hide after pointer-only focus.

**Verification:**
- `node --test scripts/test-werkschaft-release-data.mjs` passes with new auto-hide cases. CI wraps this command as `python agents-plugin-tool/scripts/ci_retry.py run pages-contracts -- node --test scripts/test-werkschaft-release-data.mjs` (`.github/workflows/pages.yml#L122-L123`).
- Targeted Playwright verification in `scripts/verify-werkschaft-site.mjs` passes (both inline mobile/desktop and container fullscreen), including Tab navigation after idle hide and keyboard-focus pinning.
- Verify the iOS native-caption handoff branch with existing fake-DOM coverage; document its inline/native-fullscreen boundary at the fullscreen code branch and record the separate manual release-cut check in `### Result` per `(10224)` / prior `(4334)`. Live native iOS rendering is not claimed by the headless phase gate.

### Result (5fbfbf70d4) - 2026-12-28

- `eb0585d3b5` hides the inline and container-fullscreen bar after 2.5 seconds of idle playback. Captions move down 48px without reflow. Keyboard focus, pause, seeking and CC interaction keep the bar visible. The first touch reveals it. Swaps and failures clear timers and listeners.
- `5fbfbf70d4` covers the timing boundary, focus modality, pointer and touch behavior, cleanup, and caption geometry. Syntax checks passed on both site scripts and both verifiers. `node --test scripts/test-werkschaft-release-data.mjs` passed 63/63. Headless `node scripts/verify-werkschaft-site.mjs '^tour-(idle|playable)-'` passed 12/12 with ffmpeg/libvpx across five viewport sizes. No warnings or skips.
- Compared desktop and compact `tour-playable-*-en-stage.png` and `tour-idle-*-en-inline-hidden.png` against the Stage 3 mockup at `7a45dbcfcd`. The frame and caption treatment match, with the production controls and approved idle behavior. Phase 2 replaces the top CC strip.
- The fake DOM verifies iOS caption handoff. At release cut, check on iOS Safari that inline auto-hide works, native fullscreen shows native controls and selected captions, and leaving fullscreen restores the overlay. Headless Chromium cannot verify native iOS rendering.

### Phase 2: Compact CC selector, 7 missing English tour VTTs, and `video-pipeline.md` 11-locale rule

**Goals:**
1. **Replace `.tour-cc-strip` with compact CC dropdown (per `(10191)`):**
   - Remove the top `.tour-cc-strip` button row from `.tour-bar-top` (`site/tour.js:146-216,244-246`, `site/landing.css:195-223,374-375`) so `.tour-bar-top` contains only the 4 dubbing language switcher buttons.
   - Retain and polish the compact `select.tour-cc` dropdown in `.tour-controls` with `Off` + all available locale tracks (11 locales on English dub), preserving native iOS fullscreen caption handoff (`site/tour.js:196-201`) and Phase 1 bar-pinning while open/focused. Bound its width so the longest native label, including Português (Brasil), keeps every control inside the 360px stage per `(10222)`.
2. **Author 7 missing English tour VTTs (`site/captions/`) & manifest/CSS updates:**
   - Translate and time-align the 7 missing English tour VTT files from the canonical `site/captions/werkschaft-tour-en-en.vtt` (93 cues): `werkschaft-tour-en-zh-Hant.vtt`, `werkschaft-tour-en-es.vtt`, `werkschaft-tour-en-fr.vtt`, `werkschaft-tour-en-de.vtt`, `werkschaft-tour-en-pt-BR.vtt`, `werkschaft-tour-en-ru.vtt`, `werkschaft-tour-en-it.vtt`.
   - Register all 7 tracks with native labels in `site/media-data.js` (`en.tracks`).
   - Add a `zh-Hant` caption font rule in `site/landing.css` alongside `en, ko, ja, zh-Hans` (Latin/Cyrillic locales inherit).
3. **Update `ai-docs/paged-templates/motion-graphics/video-pipeline.md`:**
   - Document the standing rule that English videos generate 11-locale CC VTTs (`en, ko, ja, zh-Hans, zh-Hant, es, fr, de, pt-BR, ru, it`) by default, include line-length bounds (`zh-Hant`: 34; `es, fr, de, pt-BR, ru, it`: 45), and clarify the distinction between embedded `mov_text` on new builds vs retroactive web-only VTTs (leaving `template.md` untouched per `(10114)=a`).
4. **Update CI and Playwright verification scripts:**
   - Update `scripts/test-werkschaft-release-data.mjs` (`10 -> 17` VTT count, `en` 11-locale `srclang` list, 7 new line-length bounds & end-timestamp parity, 5 caption font rules, removal of `.tour-cc-strip` assertions, coverage of `select.tour-cc` across all 11 locales).
   - Update `scripts/verify-werkschaft-site.mjs` (remove strip-button assertions, verify compact CC dropdown + sticky-stage non-clipping + 11-locale switching + 5 distinct caption font buckets, bounded selector/control geometry, and rendered two-line captions for all seven new tracks at 360px per `(10223)`).

**Verification:**
- `scripts/test-werkschaft-release-data.mjs` passes cleanly (CI parity with `.github/workflows/pages.yml:123`).
- `scripts/verify-werkschaft-site.mjs` passes (confirming desktop sticky stage non-clipping, mobile inline & fullscreen auto-hide, 11-locale CC switching, all controls inside the 360px stage, and at most two rendered caption lines for every new track).
- Confirm `git diff` leaves `ai-docs/paged-templates/motion-graphics/template.md` untouched and all 17 VTTs pass privacy/bound checks.

### Result (00380d474e) - 2026-12-28

- `6b154a7ba3` and `ffe4ccca1b` add and refine seven web-only translations. Each preserves all 93 English cue intervals through `00:04:58.593`. The longest lines contain 22 code points in Traditional Chinese and at most 40 in the other six languages.
- `a5b30630f0` keeps the four dub buttons above the player and provides one native CC selector below. At narrow widths the closed value uses an ellipsis while the options retain full native labels. The media data matches the base after removing the seven new track entries, including all published MP4 URLs. `00380d474e` documents the 11-locale default for English video builds and distinguishes new embedded subtitles from web-only additions. The diff for `template.md` is empty.
- `c1f6faed06` updates the four-track assertions and adds rendered checks. Syntax checks and `git diff --check` passed. `node --test scripts/test-werkschaft-release-data.mjs` passed 63/63, including privacy and format checks covering 17 VTTs. Headless `node scripts/verify-werkschaft-site.mjs` passed 162/162 with ffmpeg/libvpx, no skips or warnings. All 976 English-video cues fit within two lines at 360px in both site languages. Controls stayed within the frame, all 11 locales and Off worked, and five font families were verified.
- Compared desktop and compact `tour-playable-*-en-stage.png` and `tour-idle-*-en-inline-hidden.png` against the Stage 3 mockup at `7a45dbcfcd`. The frame, dub switcher and caption treatment match with the approved CC strip replacement and idle behavior per (10220).


## Resolution (2026-12-28)

Full review covered 392636a5dc..83d61fe88b. The first round found two touch issues. Commit 83d61fe88b keeps the first tap from activating hidden controls and restores idle hiding after a canceled touch on an unfocused CC picker. Chromium reproduced both issues before the fix and confirmed both fixes afterward. All 64 Node tests and 162 headless scenarios passed with no skips or warnings. Four independent large reviewers cleared the final candidate with no Critical or Important findings. At release cut, include a tap over the hidden Play and Seek controls in the iOS Safari check.
