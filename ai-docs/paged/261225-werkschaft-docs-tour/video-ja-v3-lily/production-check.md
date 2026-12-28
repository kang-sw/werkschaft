# Werkschaft Docs Tour · Japanese v3 · Production check

**6 min 14.600 s · 8 chapters · 76 steps · 2,155 Japanese speech characters**

The movie pairs Lily’s Japanese narration with default Japanese captions and selectable English and Korean tracks. Each track also ships in SRT and WebVTT. Both poster names refer to the same 1920 × 1080 JPEG from frame 11,232.

## Movie and playback

- Offline headless Chromium rendered a 1280 × 720 viewport at device scale 1.5. The capture hid the HUD and built-in captions. No external requests, page errors or console errors were recorded. Each step contained at least 24 consecutive picture runs.
- The full movie decoded successfully. The 11,238 frames run at 30 fps with chapter keyframes, a leading MP4 index and progressive H.264 High 4:2:0 video in TV-range BT.709. The encoder used x264 CRF 18 with the medium preset and two threads.
- Video and audio start at zero and end at 374.600 s. The 17,561 AAC-LC packets match the locked stereo 48 kHz master and average 188.788 kb/s against a 192 kb/s target.
- The 24-bit WAV and decoded movie each measured −16.0 LUFS, −3.3 dBTP and 3.0 LU range. The eight chapter WAVs concatenate exactly to the 17,980,800 stereo sample frames of the master.
- Extraction of the three mov_text streams reproduced 108 Japanese, 93 English and 76 Korean SRT cues with identical timings and text after line-ending normalization. English and Korean retain the approved English v3 wording. WebVTT text and timing agree with SRT.

## Timing and narration

Each chapter uses one continuous take at 1.00×. Only the visual motion clock accelerates on steps 6, 35, 36 and 37. Frame and step numbers start at zero. Character files retain provider timestamps and the selected spelling alongside the approved text. Each final provider timestamp overran the decoded take by 80 ms and was clamped.

| Chapter | Steps | Take | Characters | Source s | Start frame | Frames | Cut s | Median spectral distance |
|---|---|---|---|---|---|---|---|---|
| 1-1 | 0–15 | 1 | 208 | 41.04 | 0 | 1250 | 41.667 | 1.0120 |
| 1-2 | 16–21 | 1 | 109 | 17.84 | 1250 | 554 | 18.467 | 1.0483 |
| 1-3 | 22–33 | 1 | 343 | 58.96 | 1804 | 1788 | 59.600 | 1.0037 |
| 2-1 | 34–39 | 3 | 219 | 37.84 | 3592 | 1154 | 38.467 | 1.0935 |
| 2-2 | 40–47 | 1 | 149 | 26.56 | 4746 | 816 | 27.200 | 1.0968 |
| 2-3 | 48–59 | 1 | 499 | 87.92 | 5562 | 2656 | 88.533 | 1.0085 |
| 2-4 | 60–65 | 6 | 330 | 52.24 | 8218 | 1586 | 52.867 | 0.9983 |
| 2-5 | 66–75 | 4 | 298 | 44.80 | 9804 | 1434 | 47.800 | 1.1405 |

The eight selected reads total 367.200 s. Equivalent kana in chapters 4 and 8 preserved the Japanese pronunciation of the product name. Japanese particles and phonetic spelling keep tier labels and provider names in the Japanese speech rhythm. The narrator reads コミットのグラフ and ウィキのページ in chapter 8. The visible labels and subtitle wording are unchanged.

The RMS compressor used a threshold of 0.09, a ratio of 1.6, a 2 ms attack and a 75 ms release. Delay-compensated peak limiting at 192 kHz preceded linear two-pass loudness normalization. The only internal addition was 73,600 silent stereo sample frames after step 72 at sample 1,282,589 of chapter 8. The original seam measured −105.99 dBFS.

The comparison used 12,079 active Hann-weighted windows of 2,048 samples at 20 ms intervals, restarting at each side of the silence insertion. The table shows median Euclidean distance between unit-normalized source and decoded AAC magnitude spectra multiplied by 100. Peak level within 1 ms of chapter boundaries and both splice edges reached at most -80.61 dBFS.

## Step 72

The command prefix is present at frame 10,469. The seven spans appeared on their first frame after each measured onset. Live state checks covered all 193 frames at 1.00×, including refining at 4,492 ms, send at 4,932 ms and reply at 5,192 ms. The reply settled by 5,992 ms with 441.333 ms remaining.

| Span | Measured onset in step (ms) | First visible frame |
|---|---|---|
| 文書の | 214 | 10476 |
| レビューは | 762 | 10492 |
| 軽めにして、 | 1282 | 10508 |
| ほかに | 2376 | 10541 |
| 調整できる | 2728 | 10551 |
| 機能も | 3460 | 10573 |
| 教えて。 | 3812 | 10584 |

## Preflight measurements

| Element | Width in CSS pixels | Available |
|---|---|---|
| technical | 543.00 | 568 |
| phrase-7 | 795.16 | 822 |
| routing | 108.86 | 114 |
| request-22 | 428.19 | 448 |
| request-23 | 428.19 | 448 |

The Japanese tagline matched across the cut at steps 39 and 40. The 質問 title and final logo were visible within the viewport.

## Picture and listening review

- Reviewed decoded samples from all 76 steps and 46 additional frames. Both request bubbles, the technical heading and the final strip fit. The tagline stayed in place across the cut at steps 39–40. Hiragino Sans W5, W7 and W8 rendered the Japanese samples.
- Step 11 retains two examples from the original deck. The narrator illustrates tenfold input and cost. The chart shows a 28-fold increase.
- For each dictation phrase, checked the preceding frame, the first reveal frame, the next frame and four frames after the reveal. The caret moved as each phrase started to fade in. First reveals followed the measured onsets by 4.67–24.00 ms. All seven phrases fit one line. Both reply chips appeared before the cut.
- Listened to the decoded opening, all seven chapter joins, the revised passages, the dictated request and pause, and the closing name and tagline. The four tiers, Claude, Codex, Gemini, 利用枠, the commit graph and Wiki kept a Japanese reading. No audible click or cutoff at a join.

OpenRouter supplied Lily through elevenlabs/eleven-v4. The original 14 calls and seven additional calls used 5,323 characters for an estimated $0.42584. The pronunciation revision accounted for $0.11984 across three short probes and four full chapter reads.

## Locked deck SHA-256

- voiceover-script.json · 690f6e60279e8d5c824694fa00b416e9148e692fa7b6a8c30c76ff276adc9dd3
- narration-manifest.json · fdea2ea378da190b4af63b0af2509beb3bcfc35bbdafd6e0584bf0aca98d9690
- preview/index.html · 6702612d7f76f195a7c3a1764be1987984f99f44ff272218067e6a687b915875
- document.html · 6702612d7f76f195a7c3a1764be1987984f99f44ff272218067e6a687b915875
