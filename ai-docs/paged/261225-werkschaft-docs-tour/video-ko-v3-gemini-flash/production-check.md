# Werkschaft Docs Tour · Korean v3 · Production check

**5 min 39.833 s of picture · 8 chapters · 76 steps · 10,195 frames**

The MP4 includes Korean narration by Aoede, default Korean captions and selectable English captions. Both languages also ship as SRT and WebVTT files. The two poster names contain the same 1920 × 1080 JPEG from frame 10,189, six frame intervals before the end.

## Picture and sound

- The picture starts at zero and runs for 339.833333 s at 30 fps. The audio starts at zero and runs for 339.833333 s. The signed difference, audio minus picture, is 0.000 ms.
- The H.264 High stream has exactly 10,195 presentation timestamps and a keyframe at each chapter start. The MP4 index precedes its media. The full video and audio decoded without errors.
- Headless Chromium 159.0.8154.6 ran offline with a 1280 × 720 viewport at device scale 1.5. Every frame measured 1920 × 1080. The capture hid the controls and captions and recorded no console errors, page errors or network requests. All 76 steps showed motion, with at least 20 distinct consecutive picture runs per step.
- Two chapter workers each used libx264 with two encoder threads, the medium preset and CRF 18. The progressive 4:2:0 picture uses TV range with BT.709 matrix, primaries and transfer. Joining copied the encoded video. The picture payload excluding parameter sets and the AAC payload matched before and after colour tagging.
- The 48 kHz stereo AAC-LC stream averages 198.538 kb/s at a 192 kb/s target. All 15,931 audio packet hashes and timestamps match the reviewed AAC master. The movie clock uses 48,000 ticks per second.
- The MP4 measured **-16.0 LUFS, -3.2 dBTP and 3.0 LU range** under EBU R128. The chapter WAV files join byte for byte into the 24-bit master of 16,312,000 stereo sample frames, 1,600 per picture.
- Extraction of both mov_text tracks reproduced 93 cues per language with identical times and text after line ending normalisation. Both WebVTT files matched. Korean phrase boundaries set the clock for both languages. The English v3 lines are verbatim and all cues fit two lines.

## Timing and voice

Each chapter uses a continuous Korean take at 1.00×. OpenRouter supplied Aoede through google/gemini-3.8-flash-tts. Eight first reads and five retakes used 3,645 narration characters and 572 instruction characters, at an estimated USD 0.1244275. Listening covered the selected takes, all 110 timing excerpts and the edited joins. Chapter source durations below exclude padding. All frame and step numbers start at zero.

| Chapter | Steps | Take | Source s | First frame | Frames | Picture s | Median spectral distance |
|---|---|---|---|---|---|---|---|
| 1-1 | 0–15 | 3 | 39.37 | 0 | 1200 | 40.000 | 1.3584 |
| 1-2 | 16–21 | 1 | 19.29 | 1200 | 598 | 19.933 | 1.5499 |
| 1-3 | 22–33 | 2 | 51.88 | 1798 | 1575 | 52.500 | 1.5188 |
| 2-1 | 34–39 | 3 | 37.00 | 3373 | 1129 | 37.633 | 1.4380 |
| 2-2 | 40–47 | 1 | 22.75 | 4502 | 701 | 23.367 | 1.4961 |
| 2-3 | 48–59 | 1 | 76.68 | 5203 | 2319 | 77.300 | 1.4491 |
| 2-4 | 60–65 | 1 | 46.79 | 7522 | 1423 | 47.433 | 1.5146 |
| 2-5 | 66–75 | 1 | 38.63 | 8945 | 1250 | 41.667 | 1.6820 |

The visual clock accelerates for ten short steps. All audio retains its original tempo. The only internal silence extension was 76,800 zero sample frames in an existing pause at 22.868896 seconds of chapter 8. Removing that silence recovered the unmastered decoded recording byte for byte. The other padding leads into and out of chapters.

After RMS compression and a delay-compensated peak guard, each chapter passed two-pass linear loudness normalisation at a target of −16 LUFS and −2.8 dBTP. The spectral check compared 10,989 active windows of 2,048 samples at 20 ms intervals. The table shows the median distance between unit-normalised, Hann-weighted magnitude spectra of the original read and decoded MP4 audio, multiplied by 100. The highest peak within 1 ms of a chapter or edit boundary was -77.5 dBFS. The louder edge of the inserted pause measured -77.5 dBFS.

## Dictated request · Step 72

The command prefix is present at entry. The word clock below starts at frame 9,491. All 203 captured states matched the eleven measured onsets. Each span begins fading in on the first frame strictly after its onset at 30 fps. The largest delay was 32.000 ms. The connected sounds in 게 해 and 도 알 have estimated boundaries based on listening, the 5 ms amplitude envelope and spectral transitions.

| Span | Onset ms | First frame | Delay ms |
|---|---|---|---|
| 문서 | 172 | 9497 | 28.333 |
| 리뷰는 | 552 | 9508 | 15.000 |
| 좀 | 1143 | 9526 | 24.000 |
| 가볍게 | 1387 | 9533 | 13.333 |
| 해주고, | 1842 | 9547 | 25.000 |
| 또 | 2798 | 9575 | 2.333 |
| 뭘 | 2982 | 9581 | 18.333 |
| 바꿀 | 3307 | 9591 | 26.667 |
| 수 | 3597 | 9599 | 3.333 |
| 있는지도 | 3735 | 9604 | 32.000 |
| 알려줘. | 4184 | 9617 | 16.333 |

The Step 72 motion rate is 1.00×. Refinement starts at 4,864 ms, send at 5,304 ms, reply at 5,564 ms and settlement at 6,364 ms. The picture holds for 6,766.667 ms, including 402.667 ms after settlement.

## Visual review

The preflight covered 27 full-resolution frames in eight chapters. The browser reported Apple SD Gothic Neo, D2Coding ligature for the sampled text. The 100 px 질문 title sits inside its brackets. Both usage labels, the review chip and the companion bubble fit their available space. The tagline cut between steps 39 and 40 is clean. No clipping, unintended overlap or broken graphics appeared in the inspected frames. The layout needed no edits.

The final MP4 review covered all 76 steps on overview sheets, 31 stills captured at full resolution and reviewed in grids and 11 groups of three composer frames. Each group shows the previous frame, the first reveal and the state three frames later. The caret advances with all eleven words. The first traces of 또 and 수 are very faint, and the caret shift confirms their timing in the encoded frames. Both words are clear three frames later. The complete line fits the composer. Refinement, send, reply and the settled state appear in order. The closing wordmark and poster are sharp.

## Locked source SHA-256

- document.html · b459ca19c21eb041ef63bdc51a58be11f3e4cbe17711a40c513217cafca7a06c
- preview/index.html · b459ca19c21eb041ef63bdc51a58be11f3e4cbe17711a40c513217cafca7a06c
- narration-manifest.json · 4726d139715b292f971814cc495dbc7fec6412e0873c9a8ecc2fc2e2c7d143f3
- voiceover-script.json · 225ad1bdefb4a75845d234404691b3aa72b63ffdabab4f8a76df53ff7a338ad2
