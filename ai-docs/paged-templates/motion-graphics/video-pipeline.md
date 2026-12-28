# Motion graphics v3: video pipeline

Read only after the HTML deck is built. Blocking, geometry, clock, `window.__mg`, deck gates: `template.md`. Manifests, language variants, audio, subtitles, encodes live in the document build, not this folder.

## Stages

Deck built → review motion → script per step ID → pin/localize → TTS → sync manifest → master → capture.

### 1. Pin and localize
- Pin approved HTML by SHA-256 (required build input). Each language generated from it; exact count per replacement; fail on missing/ambiguous/leftover.
- Translate SVG labels, a11y text, typed fragments, captions. Phonetics (acronyms, terms, brands) in separate `spoken` table, never on screen.
- `node --check` each inline script; balanced tags; tag/SVG/page/step counts, ordered IDs, chapters, local steps match source.
- Scan: source-language residue, placeholders, private paths, credentials, unintended names.
- Per language on capture host: rendered fonts, glyphs, mono labels, masks, punctuation, line breaks, collisions; overflow sweep, reflow/rewrite, rerun.

### 2. TTS and alignment
- `elevenlabs/eleven-v4` (OpenRouter) or equivalent; key from env only, never in HTML/logs/manifests.
- Audition samples; one continuous take per chapter×language. Log model, voice, settings, script digest, calls, retries, accepted take, cost. Fix readings; regenerate damaged phrases in context.
- Char/word timestamps → step boundaries via spoken text (fallback: manual). Clamp tail to decoded length; check monotonicity; audition cuts; recompute offsets after trim/silence.
- **`tempo=1.00`, zero time-stretch:** no `atempo`, `rubberband`, any speed change (metallic artifacts). Long narration → longer holds; short beat → raise `motionRate`. Silence only in existing pauses; still rushed → rewrite/retake.

### 3. `sync-manifest.json` (per language; join by ID; browser manifest stays nominal)

- Top: language, source SHA-256, frame rate, sample rate, total frames, ordered `steps`.
- Step: `id`, `chapter`, `localStep` (0-based on page); `nominalHoldMs` (= `holdMs`), `visualSettleMs` (nominal clock); `speechStartMs`, `speechEndMs` (absolute decoded ms, aligned track); `startFrame` (inclusive), `endFrame` (exclusive), 30 fps; `motionRate` (positive visual-only multiplier, default 1); `captions` (localized `{startMs, endMs, lines}`, absolute, plain text).
- Quantize cumulative boundaries once; ranges positive, contiguous, 0→total.
- 48 kHz: 1600 samples/frame/channel; offset = `frame * 1600`.
- Frame `f` of step `i`: `seek(i, (f - startFrame) * 1000 / 30 * motionRate)`; last frame must reach `visualSettleMs` within nominal hold. `setTime`: nominal preview only.

### 4. Master and subtitles
- Join equal-format chapter WAVs sample-exactly; check seams, total samples/channel = total frames × 1600.
- Gentle dynamics + peak guard → 2-pass `loudnorm` (pass-1 measurements + offset into pass 2): −16 LUFS integrated, TP ≤ −2 dBTP, 48 kHz; recheck duration.
- AAC-LC ~192 kbps; re-measure decoded output; add headroom if overshoot.
- SRT + VTT per language; English videos default to all 11 locale CC VTTs (`en, ko, ja, zh-Hans, zh-Hant, es, fr, de, pt-BR, ru, it`). New builds embed language-tagged `mov_text` in MP4; retroactive captions for existing published MP4s ship as web-only VTTs without remuxing.
- Cues: 1–2 lines; code points/line (`Array.from(line).length`) ≤ 34 for `ko, ja, zh-Hans, zh-Hant` and ≤ 45 for `en, es, fr, de, pt-BR, ru, it` (aim shorter); no markup/entities; positive duration; no overlap; `end <= duration` after rounding.
- VTT: begins `WEBVTT\n\n`; UTF-8 no BOM; LF only; blank line between cues; exactly one trailing LF.

### 5. Capture and encode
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

## Video release gates

Deck gates in `template.md` also apply. Rerun affected gates after any fix.

- [ ] Manifest totals; subtitle syntax/timing (both formats); captions on/off playback.
- [ ] Probe delivered file: codec, profile, dimensions, frame count, color range/tags, chapter keyframes, audio format, language tracks, duration.
- [ ] Measure integrated loudness and true peak on delivered file.
- [ ] Full A/V decode, errors fatal.
- [ ] Human, video: poster, subtitle placement.
- [ ] Human, audio: every take, chapter join, technical/brand pronunciation, full mix.
- [ ] Human, sync: speech, motion, captions agree.
