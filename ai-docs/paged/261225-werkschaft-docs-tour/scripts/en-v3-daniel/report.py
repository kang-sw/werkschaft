from master import *
v=load('qa/verified.json')
spec=load('qa/spectral.json')
assert sha(S/(name+'.mp4'))==v['hash']
r=z['steps'][72]
table=[]
for c,d in zip(z['chapters'],spec):
 table.append('| {chapter} | {firstStep}–{lastStep} | {selectedPass} | {wordCount} | {sourceSeconds:.2f} | {startFrame} | {frameCount} | {videoSeconds:.3f} | '.format(**c)+f"{d['median'][-1]:.4f} |")
words=[]
for w,f in zip(r['voiceSync']['words'],r['wordAppearanceFrames']):
 words.append(f"| {w['text']} | {w['atMs']} | {f} |")
report="""# Werkschaft Docs Tour · English v3 · Production check

**4 min 59.867 s of picture · 8 chapters · 76 steps · 675 English words**

The MP4 contains Daniel’s English narration, default English captions and selectable Korean captions. Both languages also ship separately as SRT and WebVTT. The two poster filenames contain the same clean 1920 × 1080 JPEG from frame 8,990.

## Delivery

- The full MP4 decoded without audio or video errors. Both streams start at zero. The H.264 High stream runs at 30 fps with 8,996 distinct presentation timestamps and a keyframe at every chapter start. The index precedes the media data.
- Offline headless Chromium rendered the 1280 × 720 document at device scale 1.5. The HUD was absent and captions were hidden. Every captured frame measured 1920 × 1080. The capture recorded zero console errors, page errors and external requests. Every step showed motion, with at least 15 distinct consecutive picture runs per step.
- The encoder used x264 High, CRF 18, medium preset, progressive YUV 4:2:0 and TV range. The metadata pass set all three BT.709 colour fields. Picture and audio payload hashes remained identical after tagging.
- AAC-LC stereo runs at 48 kHz and averages 192.268 kb/s. The 14,058 packets each span 1,024 samples, including the priming packet offset by one packet duration. The movie clock uses 48,000 ticks per second. Audio ends at 299.882667 seconds, 16 ms after the picture, in silence.
- Both the 24-bit WAV and the decoded MP4 measured **−16.0 LUFS, −3.0 dBTP and 2.5 LU range** under EBU R128. All eight chapter WAVs concatenate exactly to the master’s 14,393,600 stereo sample frames, with 1,600 sample frames for each picture.
- Extraction of both mov_text streams reproduced 93 English and 76 Korean SRT cues exactly after normalising line endings. WebVTT content and times matched. English cues use the first and last spoken word of a phrase. Korean uses each step’s speech boundaries. All cues fit two lines of up to 42 characters. The English script is unchanged. Review of all 76 Korean lines led to 55 revisions, including the printed OK, running summary and follow-up actions.

## Timing and voice

A continuous take supplies each chapter. The source column excludes added silence. Frame numbers start at zero. All eight voice tracks run at 1.00×. Short visual beats use a faster motion clock only where the image needs time to settle. The overall rate is 135.06 written words per minute.

| Chapter | Steps | Take | Words | Source s | Start frame | Frames | Cut s | Median spectral distance |
|---|---|---|---|---|---|---|---|---|
"""+'\n'.join(table)+"""

The word files preserve provider seconds, canonical spellings and absolute millisecond boundaries. Each provider’s final word end extended 80 ms beyond the decoded take and was clamped to its decoded duration. Listening and waveform inspection refined chapter openings, words adjacent to direction tags and the dictated request. A 1.2-second silent extension inside the existing pause at 21.200 seconds of chapter 8 leaves room for the reply. Removing those 57,600 silent stereo sample frames recovers the original decoded read byte for byte before mastering.

The compressor used an RMS threshold of 0.09, a 1.6 ratio, 2 ms attack and 75 ms release. The compressed sources lacked enough peak headroom for linear loudness correction. A delay-compensated limiter at 192 kHz caught the peaks before the two loudness passes. FFmpeg confirmed linear mode on all eight chapters at targets of −16 LUFS, −2.8 dBTP and 11 LU range. Gain trim and silence padding followed. The fast AAC coder gave the smallest spectral difference in the chapter 8 comparison at a target of 192 kb/s.

The spectral audit compared 10,366 active windows of 2,048 samples at 20 ms intervals using Hann weighting. The table reports the median Euclidean distance between unit-normalised magnitude spectra of the original read and decoded AAC, multiplied by 100. Every median stayed below 2.0. All chapter boundaries were silent, and peaks within 1 ms of both edges of the inserted pause stayed below −78 dBFS.

## Dictated request · Step 72

The typed command is already present on entry. The measured onsets below are relative to frame 8,368. The driver displays each word on the first frame strictly after its onset, within one frame at 30 fps. All 174 frames passed the live state assertions. Extracted MP4 frames showed the words appearing in order, followed by refining, send and the complete reply with both chips.

| Word | Onset ms | First visible frame |
|---|---|---|
"""+'\n'.join(words)+"""

The visual clock runs at 1.00×. Refining starts at 4,028 ms, send at 4,468 ms and reply at 4,728 ms. The card settles by 5,528 ms. The step runs for 5,800 ms, allowing 1,072 ms for the reply.

## Listening and picture checks

All twelve takes were auditioned through their final words. Review covered a frame from every step, the word sequence above and the final title. Listening to the finished soundtrack included all seven joins.

| Seconds in the master | Observation |
|---|---|
| 0–7.3 and 21.6–37.5 | The repeated tokens have separate beats. The price comparison leads into compaction and the qualification about loss. Step 11 uses a tenfold spoken example while the approved chart shows a 28-fold example. Both are preserved. |
| 46.35–52 and 59.95–65.9 | The last compaction line resolves before the new model appears. The fourth take restores clear consonants on “Both” and “Match”. |
| 84.65–93 and 119.97–130.8 | The cost payoff lands before the three habits. The name is clear before the roles appear. |
| 143.8–151.1 and 172–183.5 | The conversation leads to questions. Parfait, strawberries and bananas are distinct. |
| 214.3–221.4 and 251.23–264 | The Whiteboard resolves before routing. The closing figures are 82.7 billion tokens over 35 days at a 95.3 per cent cache hit rate. |
| 275.4–end | The spoken request, reply pause and closing list are clear. The second take gives “local first” a clean onset. The final logo remains fully assembled. |

OpenRouter supplied Daniel through elevenlabs/eleven-v4. Eight first reads and four retries used 6,618 input characters, an estimated $0.52944 at $0.08 per thousand characters. No old recordings were reused.

## Locked source SHA-256

"""+'\n'.join('- '+f+' · '+h for f,h in load('locked-inputs.json').items())+'\n'
(S/'production-check.md').write_text(report)
