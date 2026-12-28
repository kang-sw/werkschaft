# Werkschaft Docs Tour · Simplified Chinese v3 · Production check

**5 min 21.600 s · 8 chapters · 76 steps · 9,648 frames**

Lily narrates in Mandarin. Simplified Chinese captions are on by default. English and Korean are selectable. All three tracks also ship as SRT and WebVTT.

## Delivery

- Full decoding completed without errors. The 1920 × 1080 progressive video runs at 30 fps with a keyframe at each chapter start. Both streams start at zero and end at 321.600 seconds. The MP4 index precedes the media data.
- Offline Chromium rendered the 1280 × 720 deck at device scale 1.5. The player controls and built-in captions stayed hidden. Capture logged no page errors, console errors or external requests. Each step had at least 18 distinct consecutive picture runs.
- Two capture workers used x264 High with two encoder threads each, CRF 18, medium preset, 4:2:0 and limited-range BT.709. The assembled picture slices match the chapter encodes. Both poster names contain the same clean JPEG of frame 9,642.
- The stereo AAC-LC stream averages 189.963 kb/s at 48 kHz. Its 15,076 packets match the mastered AAC, including the priming packet. The 24-bit WAV and decoded MP4 measured -16.0 LUFS, -3.1 dBTP and 2.7 LU range. The eight WAVs concatenate exactly to 15,436,800 stereo sample frames.
- The three extracted mov_text tracks reproduce 76 Chinese, 93 English and 76 Korean cues after line-ending normalization. WebVTT text and timing match. Chinese and Korean use Mandarin step boundaries. English uses Mandarin step and phrase boundaries with the approved English wording.

## Timing and voice

Each chapter uses one uninterrupted read at 1.00×. Only the picture clock accelerates on short beats. The chapter files retain the provider timestamps in seconds and aligned millisecond positions. Step and frame numbers begin at zero.

| Chapter | Steps | Take | Characters | Source s | Start frame | Frames | Cut s | Median spectral distance |
|---|---|---|---|---|---|---|---|---|
| 1-1 | 0–15 | 2 | 157 | 34.80 | 0 | 1062 | 35.400 | 1.1779 |
| 1-2 | 16–21 | 1 | 69 | 15.68 | 1062 | 489 | 16.300 | 1.0785 |
| 1-3 | 22–33 | 1 | 241 | 51.60 | 1551 | 1566 | 52.200 | 1.1047 |
| 2-1 | 34–39 | 1 | 161 | 33.20 | 3117 | 1014 | 33.800 | 1.1396 |
| 2-2 | 40–47 | 1 | 104 | 22.08 | 4131 | 681 | 22.700 | 1.2878 |
| 2-3 | 48–59 | 2 | 349 | 77.76 | 4812 | 2351 | 78.367 | 1.1144 |
| 2-4 | 60–65 | 1 | 250 | 43.36 | 7163 | 1319 | 43.967 | 1.1444 |
| 2-5 | 66–75 | 1 | 190 | 35.84 | 8482 | 1166 | 38.867 | 1.1820 |

Chapter 8 contains 73,600 extra silent sample frames at source time 21.270 seconds for the reply. Removing these samples restores the original pre-master PCM byte for byte. The spectral check compares 10,974 active windows of 2,048 samples at 20 ms intervals, restarting at the edit. The distance above is 100 times the Euclidean distance between normalized Hann-windowed magnitude spectra of the source and decoded movie. The highest peak within 1 ms of a chapter or edit boundary was -79.64 dBFS.

## Dictated request · Step 72

The command appears on entry at frame 8,997. All 179 frames passed the live state checks. Each phrase first appeared within one frame of the measured Mandarin onset. The visual clock stayed at 1.00×.

| Phrase | Onset ms | First visible frame | Delay ms |
|---|---|---|---|
| 文档的 | 195 | 9003 | 5.000 |
| 审查 | 594 | 9015 | 6.000 |
| 简化 | 1077 | 9030 | 23.000 |
| 一点， | 1465 | 9041 | 1.667 |
| 再给我 | 2107 | 9061 | 26.333 |
| 看看 | 2459 | 9071 | 7.667 |
| 还有 | 2904 | 9085 | 29.333 |
| 什么 | 3125 | 9091 | 8.333 |
| 能调的。 | 3344 | 9098 | 22.667 |

Refinement starts at 4,024 ms, send at 4,464 ms and reply at 4,724 ms. The two-line reply and both chips settle by 5,524 ms, with 442.667 ms before the next step.

## Checks

Preflight covered all eight chapters and recorded 117 frames. It included both sides of the tagline cut, the 410 px request bubble, the lead label, worker context, chat, whiteboard, routing and usage, commit times, lock timeline, dictated reply, closing chips and poster. The movie checks extracted a contact sheet entry for every step and 83 full-size frames.

Listening checks covered the original takes, all seven joins in the mastered AAC and the dictated request. In chapter 1, 信息 sounds close to the synonymous 讯息 on both takes. Chapter 6 uses take 2 for clearer 待答. The added pause has no audible click or clipping.

OpenRouter supplied Lily through elevenlabs/eleven-v4. The 10 requests used 2,027 input characters at an estimated cost of USD 0.16216.

## Visual review

- Review covered a decoded frame from every step. At step 11 the narration gives a tenfold example while the chart illustrates a 28-fold example. Both follow the approved deck.
- Chromium used PingFang SC for Chinese glyphs at all nine font checks. The tagline at frames 4,130 and 4,131 stayed on the same baseline. Its horizontal center shifted by just 0.03125 CSS pixels.
- The 410 px request, 主智能体 label and worker context columns fit. The whiteboard, routing cards, usage figures and commit times remained legible. A line break in the lock timeline marker was corrected before capture. The red badge contains both characters of 现在 on one line across frames 8,675 through 8,677.
- Review compared the frame before, at and after each of the nine phrase reveals. The decoded blue caret advanced on every scheduled frame. The text fades in from low opacity. Refinement, send and the two-line reply with both chips appear in sequence.
- All four closing chips fit, and the logo, 本地优先 line and product description are complete in poster frame 9,642.

## Locked source SHA-256

- document.html · d3593846733ef71fc68030bccc6e010be15f1f842e5b2cee2b2312fa5815f263
- preview/index.html · d3593846733ef71fc68030bccc6e010be15f1f842e5b2cee2b2312fa5815f263
- narration-manifest.json · 712ec84ea7b71fbf895b9c2bb3f292812f00a5a99bf40a67841ea6ab414ca215
- voiceover-script.json · 2cb4e04a0fae033a7c2258475a4596f86e18837736b3cf50fb1ef1f0ec00d957
- voiceover-script.md · 0603b3a4bc058ae83e6983f4abd8376a373b49897d825a1d2e8c817e47f30520
- en-v3-zh-captions.json · ec85be763f96adc4d4cb74b6359ef2c8b312d19d6afae463c4a6561d1bb2f40a
