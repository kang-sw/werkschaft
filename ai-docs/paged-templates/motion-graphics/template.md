# Motion graphics v3

## Format and look source

- Source: narrated motion-graphics reference. Light Swiss Editorial (mechanism) → dark Living UI Cockpit (action in working layout).
- `template.html` (standalone) + this guide (keep alongside). Copy HTML; keep shared style/script; copy/remove whole sections; unique IDs.
- Six sample pages = placeholder copy, illustrative geometry: replace bracketed labels, accessible descriptions, proportions, counters with approved material.
- **Bundled assets** — None: all inline, installed system fonts, zero external requests.
- Manifests, language variants, audio, subtitles, encodes live in the document build, not this folder.

## Page kinds

| `data-kind` | Surface | Use / motion |
|---|---|---|
| `cover` | Light | Masked hero line → connector → thesis |
| `svg-motion-stage` | Light | Node graph, converging/diverging wires → axis, proportional meter, counter |
| `comparison-telemetry` | Light | Baseline holds left; alternative enters right; SVG bars share scale/units |
| `closing-lockup` | Light | Takeaway + one CTA; move last to close |
| `part-divider` | Dark; light without `.dark` | Act cut, masked title |
| `living-ui-stage` | Dark | Press, type, card + chip, detail panel, state cut + final trace |

## Geometry and tokens

- `.page` 1280×720 px; `data-safe="48"` on each; rails 64px from sides; 48px margin clear on all sides, camera moves included. Page numbers follow DOM order.
- Bleed: `<div class="mg-bg mg-bleed"><div data-bleed>…</div></div>`. Mark decoration only (whole subtree bounds-exempt, clipped by wrapper); no meaningful content inside; siblings and enclosing geometry stay gated.

- Light → `.dark`: `--paper` #f3f2ee → `--night` #10131a; `--card` #fffefb → #1b2130; `--ink` #141b2d → #f5f8ff; `--accent` #245ee7 → `--night-accent` #84baff.
- `--muted` supporting copy; `--hair` fine rules; `--sans` text; `--mono` labels; tabular counter digits; balanced headings/captions.
- Kind-scoped classes: `cv-`, `sm-`, `ct-`, `cl-`, `pd-`, `lu-`.
- Layers, bottom up: `.mg-bg` `.mg-mid` `.mg-svg` `.mg-fg` `.mg-type` `.mg-fx`.
- Camera: `--cam-x`/`--cam-y` (px), `--cam-z` (unitless); headings/rails outside `.mg-camera`; zoom inside clipped viewport (see cockpit).
- `lang` on root and mixed-language runs. CJK: `:lang(ko)`/`:lang(ja)`/`:lang(zh)` → regional fonts, letter-spacing 0, line-height 1.45; `zh` covers `zh`, `zh-Hans`, `zh-CN` (Simplified stack). Mono falls back to regional sans (Hangul for Korean). Korean keeps words intact. Leave mask room for tall glyphs.

## Presentation and print

- Base URL: scrollable overview, settled; native scroll keys.
- Present: **F** (fullscreen) / **Enter** (window). Next: **Enter** **Space** **→** **↓** **PageDown**. Back: **←** **↑** **PageUp**. First/last: **Home** **End**.
- Page boundaries cut; deck ends hold. Fit: `min(innerWidth / 1280, innerHeight / 720)`.
- **Esc**: to overview, re-entry from first beat; if opened isolated, stays on beat, re-entry replays it.

URL: `?s=N&step=K&instant=1&capture=1`, any subset.

| Flag | Effect |
|---|---|
| `s=N` | Page N (1-based), top-left fit; alone → last settled step |
| `step=K` | Local step (0-based, clamped); page 1 if no `s` |
| `instant=1` | Settled, zero transitions, ambient frozen; alone → page 1 final beat. Omit for video |
| `capture=1` | Suppresses HUD, built-in captions, page numbers; no autoplay; first beat if no page selector |

Print (base URL, after ready):
- `@page { size: 1280px 720px; margin: 0; }`; CSS page size, background graphics on, browser headers/footers off; screen isolation/fit/presentation rules don't apply.
- Settled state: final camera/panels; `data-until` expired gone; full counters/text; animations at base end styles; HUD/preview captions off.
- Final page break `auto`; verify one PDF sheet/page; inspect typesetting.

## Clock authoring

- Page: `data-chapter`, inclusive `data-max-step`. Local steps 0-based, contiguous; exactly one entering anchor/step (unique `id`, positive `data-hold-ms`); others may share `data-step`.
- `data-step="N"` enters at N; `data-until="N"` exits at N (exclusive; after entry, same page). Omit start → visible initially; omit end → persists to print.
- `.is-on` = active; `.is-enter` = fresh entry during motion. Settled pose in base CSS.
- Animate: `.mg-pop` `.mg-drop` `.mg-rise` `.mg-wipe`, `.mask-line` + inner span, `.mg-draw` (normalized SVG path). `.mg-float` on separate wrapper (transform conflict). Reflow/camera: explicit start keyframes, never previous frame.
- Counter: `data-count` on empty span with own `data-step`; units outside; plain decimal, no grouping. Authored decimals kept, incl. trailing zeros (`2.40`), in motion, settle, print.
- Typing: `data-timeline` on empty stepped span: `{"words":[{"text":"[One","atMs":80},{"text":" phrase]","atMs":460}]}`. Ordered `atMs` in `[0, hold)`; spaces inside fragments; full prefix rebuilt per sample; keep complete text for print.

## Engine API: `window.__mg`

`await ready` (fonts, image decode) first. Indices global 0-based unless "local"; page numbers 1-based.

| Member | Contract |
|---|---|
| `manifest()` | Fresh `{stepCount, totalMs, steps}`; step `{id, page, chapter, localStep, holdMs, startMs}`. Startup validates cue ranges, contiguity, one anchor/step, unique IDs, word timelines, DOM count, finite positive holds/total, strictly increasing contiguous time ranges |
| `goStep(i, {instant: true})` | Settled immediately. No options: preview plays once from 0; capture parks at 0 |
| `seek(i, localMs)` | Stops playback; synchronous sample; ms clamped to hold; bad index/nonfinite throws |
| `setTime(ms)` | Nominal deck clock; boundary → next step; clamped to first/last frame |
| `checkOverflow()` | `{page, element, reason}[]`: visible `scrollWidth`/`scrollHeight` overflow, safe-margin bounds (logical px), SVG text (spans included) outside owning viewport. Require `[]` per page/step |
| `state()` | Manifest entry + `{step, localMs, instant, capture}`; pre-isolation `{overview: true, capture}` |

Sweep (no instant mode; also inspect stills via `goStep(i, {instant: true})`):

```js
const mg = window.__mg;
await mg.ready;
const { steps } = mg.manifest();
for (const [i, step] of steps.entries()) {
  for (const t of [0, step.holdMs / 2, step.holdMs]) {
    mg.seek(i, t);
    const errors = mg.checkOverflow();
    if (errors.length) throw new Error(JSON.stringify({ id: step.id, t, errors }));
  }
}
```

- Seek pauses `page.getAnimations({subtree: true})` and sets `currentTime` = beat-local ms; `mg-float` runs on ms since page entry (phase carries across beats); only preview uses wall time.
- Custom reversible CSS animations: `animation-fill-mode: both` (or `forwards`), else backward seeks lose them.
- Recompute custom text/position/style on every seek (earlier/repeated included). **Banned:** timers, randomness, cumulative simulation, document selector patches.

## Video pipeline

Block motion → review → script per step ID → pin/localize → TTS → sync manifest → master → capture.

**1. Block and script**
- Continuous canvas, dense beats, visible action every step. Draft: holds 0.75–6.8s, 135 wpm.
- Connector lands before its label.
- Act 1: flat SVG fills, hairlines, one accent/scene; `pathLength="1"` + `stroke-dashoffset` 1→0; trajectories from elapsed time; no clipart/heavy strokes.
- Act 2: cursor press → words form request → layout changes; cut unrelated states; no blur/fake crossfade.
- `visualSettleMs` = last meaningful entrance end (delays, typing, counters; not loops).

**2. Pin and localize**
- Pin approved HTML by SHA-256 (required build input). Each language generated from it; exact count per replacement; fail on missing/ambiguous/leftover.
- Translate SVG labels, a11y text, typed fragments, captions. Phonetics (acronyms, terms, brands) in separate `spoken` table, never on screen.
- `node --check` each inline script; balanced tags; tag/SVG/page/step counts, ordered IDs, chapters, local steps match source.
- Scan: source-language residue, placeholders, private paths, credentials, unintended names.
- Per language on capture host: rendered fonts, glyphs, mono labels, masks, punctuation, line breaks, collisions; overflow sweep, reflow/rewrite, rerun.

**3. TTS and alignment**
- `elevenlabs/eleven-v4` (OpenRouter) or equivalent; key from env only, never in HTML/logs/manifests.
- Audition samples; one continuous take per chapter×language. Log model, voice, settings, script digest, calls, retries, accepted take, cost. Fix readings; regenerate damaged phrases in context.
- Char/word timestamps → step boundaries via spoken text (fallback: manual). Clamp tail to decoded length; check monotonicity; audition cuts; recompute offsets after trim/silence.
- **`tempo=1.00`, zero time-stretch:** no `atempo`, `rubberband`, any speed change (metallic artifacts). Long narration → longer holds; short beat → raise `motionRate`. Silence only in existing pauses; still rushed → rewrite/retake.

**4. `sync-manifest.json`** (per language; join by ID; browser manifest stays nominal)

- Top: language, source SHA-256, frame rate, sample rate, total frames, ordered `steps`.
- Step: `id`, `chapter`, `localStep` (0-based on page); `nominalHoldMs` (= `holdMs`), `visualSettleMs` (nominal clock); `speechStartMs`, `speechEndMs` (absolute decoded ms, aligned track); `startFrame` (inclusive), `endFrame` (exclusive), 30 fps; `motionRate` (positive visual-only multiplier, default 1); `captions` (localized `{startMs, endMs, lines}`, absolute, plain text).
- Quantize cumulative boundaries once; ranges positive, contiguous, 0→total.
- 48 kHz: 1600 samples/frame/channel; offset = `frame*1600`.
- Frame `f` of step `i`: `seek(i, (f - startFrame) * 1000 / 30 * motionRate)`; last frame must reach `visualSettleMs` within nominal hold. `setTime`: nominal preview only.

**5. Master and subtitles**
- Join equal-format chapter WAVs sample-exactly; check seams, total samples/channel = total frames × 1600.
- Gentle dynamics + peak guard → 2-pass `loudnorm` (pass-1 measurements + offset into pass 2): −16 LUFS integrated, TP ≤ −2 dBTP, 48 kHz; recheck duration.
- AAC-LC ~192 kbps; re-measure decoded output; add headroom if overshoot.
- SRT + VTT per language; language-tagged `mov_text` in MP4.
- Cues: 1–2 lines; code points/line (`Array.from(line).length`) ≤ EN 45, KO/JA/zh-Hans 34 (aim shorter); no markup/entities; positive duration; no overlap; `end <= duration` after rounding.
- VTT: begins `WEBVTT\n\n`; UTF-8 no BOM; LF only; blank line between cues; exactly one trailing LF.

**6. Capture and encode**
- Playwright default `chrome-headless-shell`; 1280×720, `deviceScaleFactor: 1.5` (→1920×1080 PNG); local file `?capture=1`; block/report external requests; fail on console/page errors; await ready.
- Delivery manifest at 30 fps: synchronous seek → device-scale screenshot, screenshot animations left enabled (keeps paused positions); fixed browser/fonts/renderer/scale; pipe in order.
- Full-range RGB → TV-range BT.709 before tagging; 30 fps PNG input; `-force_key_frames` at chapter starts:

```text
-vf scale=out_color_matrix=bt709:out_range=tv,format=yuv420p
-c:v libx264 -profile:v high -crf 18 -preset medium -threads 2
-color_range tv -color_primaries bt709 -color_trc bt709 -colorspace bt709
-c:a aac -profile:a aac_low -ar 48000 -b:a 192k -c:s mov_text -movflags +faststart
```

- Poster: settled, no HUD/captions. Optional mobile/review proxy: 1280×720, CRF 24, AAC 112k, `+faststart`.

## Mandatory release gates

Rerun affected gates after any fix.

- [ ] Seek determinism: identical PNG bytes on repeat/out-of-order seeks (far jumps, typing, reflow, camera).
- [ ] All languages: zero overflow, page/console errors, external requests.
- [ ] Manifest totals; subtitle syntax/timing (both formats); captions on/off playback.
- [ ] Probe delivered file: codec, profile, dimensions, frame count, color range/tags, chapter keyframes, audio format, language tracks, duration.
- [ ] Measure integrated loudness and true peak on delivered file.
- [ ] Full A/V decode, errors fatal.
- [ ] Human, frames: every step (entry, peak, settled), poster, CJK shapes, cut continuity, subtitle placement.
- [ ] Human, audio: every take, chapter join, technical/brand pronunciation, full mix.
- [ ] Human, sync: speech, motion, captions agree.
