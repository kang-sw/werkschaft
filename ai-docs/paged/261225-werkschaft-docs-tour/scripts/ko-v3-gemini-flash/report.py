"""Produce an English QA record from the verified deliverables."""
import sys
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
from video import *

def report():
    movie=load(VROOT/SYNC)
    proof=load(QA/"verified.json")
    pre=load(QA/"preflight.json")
    layout=load(QA/"layout.json")
    pics=load(QA/"pictures.json")
    spec=load(QA/"spectral.json")
    notes=load(QA/"visual-review.json")
    assert notes["preflight"]==digest(QA/"preflight.json")== (QA/"approved-preflight").read_text().strip()
    assert notes["pictures"]==digest(QA/"pictures.json")
    assert proof["sha"]==pics["movie"]==digest(FINAL) and proof["sync"]==digest(VROOT/SYNC)
    assert all(digest(PICS/n)==h for n,h in pics["files"].items())
    assert pics["poster"]==digest(VROOT/POSTERS[0])==digest(VROOT/POSTERS[1])
    assert len(spec)==8
    chapter=[]
    for c,d in zip(z["chapters"],spec,strict=True):
        assert d["chapter"]==c["chapter"]
        chapter.append("| {chapter} | {firstStep}–{lastStep} | {selectedPass} | {sourceSeconds:.2f} | {startFrame} | {frameCount} | {videoSeconds:.3f} | ".format(**c)+f"{d['median'][-1]:.4f} |")
    chapter="\n".join(chapter)
    words="\n".join(f"| {d['text']} | {d['atMs']} | {d['firstFrame']} | {d['delayMs']:.3f} |" for d in proof['words'])
    video=movie['video']
    audio=movie['audio']
    s=movie["steps"][72]
    start=s['startFrame']
    samples=sum(r['windows'] for r in spec)
    metric=audio['mp4EbuLufsTruePeakLra']
    max_onset=max(d['delayMs'] for d in proof['words'])
    peak=max(max(d['peak']) for d in spec)
    peaks=max(spec[-1]['peak'][-2:])
    hashes="\n".join("- "+k+" · "+v for k,v in manifest_deck().items())
    text=f"""# Werkschaft Docs Tour · Korean v3 · Production check

**5 min 39.833 s of picture · 8 chapters · 76 steps · 10,195 frames**

The MP4 includes Korean narration by Aoede, default Korean captions and selectable English captions. Both languages also ship as SRT and WebVTT files. The two poster names contain the same 1920 × 1080 JPEG from frame {POSTER_FRAME:,}, six frame intervals before the end.

## Picture and sound

- The picture starts at zero and runs for {video['videoDurationSeconds']:.6f} s at 30 fps. The audio starts at zero and runs for {audio['mp4DurationSeconds']:.6f} s. The signed difference, audio minus picture, is {audio['durationDeltaMs']:.3f} ms.
- The H.264 High stream has exactly 10,195 presentation timestamps and a keyframe at each chapter start. The MP4 index precedes its media. The full video and audio decoded without errors.
- Headless Chromium {pre["version"]} ran offline with a 1280 × 720 viewport at device scale 1.5. Every frame measured 1920 × 1080. The capture hid the controls and captions and recorded no console errors, page errors or network requests. All 76 steps showed motion, with at least {proof['minimum']} distinct consecutive picture runs per step.
- Two chapter workers each used libx264 with two encoder threads, the medium preset and CRF 18. The progressive 4:2:0 picture uses TV range with BT.709 matrix, primaries and transfer. Joining copied the encoded video. The picture payload excluding parameter sets and the AAC payload matched before and after colour tagging.
- The 48 kHz stereo AAC-LC stream averages {audio["mp4Bitrate"]/1000:.3f} kb/s at a 192 kb/s target. All {proof['audioPackets']:,} audio packet hashes and timestamps match the reviewed AAC master. The movie clock uses 48,000 ticks per second.
- The MP4 measured **{metric[0]:.1f} LUFS, {metric[1]:.1f} dBTP and {metric[2]:.1f} LU range** under EBU R128. The chapter WAV files join byte for byte into the 24-bit master of 16,312,000 stereo sample frames, 1,600 per picture.
- Extraction of both mov_text tracks reproduced 93 cues per language with identical times and text after line ending normalisation. Both WebVTT files matched. Korean phrase boundaries set the clock for both languages. The English v3 lines are verbatim and all cues fit two lines.

## Timing and voice

Each chapter uses a continuous Korean take at 1.00×. OpenRouter supplied Aoede through google/gemini-3.8-flash-tts. Eight first reads and five retakes used 3,645 narration characters and 572 instruction characters, at an estimated USD 0.1244275. Listening covered the selected takes, all 110 timing excerpts and the edited joins. Chapter source durations below exclude padding. All frame and step numbers start at zero.

| Chapter | Steps | Take | Source s | First frame | Frames | Picture s | Median spectral distance |
|---|---|---|---|---|---|---|---|
{chapter}

The visual clock accelerates for ten short steps. All audio retains its original tempo. The only internal silence extension was 76,800 zero sample frames in an existing pause at 22.868896 seconds of chapter 8. Removing that silence recovered the unmastered decoded recording byte for byte. The other padding leads into and out of chapters.

After RMS compression and a delay-compensated peak guard, each chapter passed two-pass linear loudness normalisation at a target of −16 LUFS and −2.8 dBTP. The spectral check compared {samples:,} active windows of 2,048 samples at 20 ms intervals. The table shows the median distance between unit-normalised, Hann-weighted magnitude spectra of the original read and decoded MP4 audio, multiplied by 100. The highest peak within 1 ms of a chapter or edit boundary was {peak:.1f} dBFS. The louder edge of the inserted pause measured {peaks:.1f} dBFS.

## Dictated request · Step 72

The command prefix is present at entry. The word clock below starts at frame {start:,}. All 203 captured states matched the eleven measured onsets. Each span begins fading in on the first frame strictly after its onset at 30 fps. The largest delay was {max_onset:.3f} ms. The connected sounds in 게 해 and 도 알 have estimated boundaries based on listening, the 5 ms amplitude envelope and spectral transitions.

| Span | Onset ms | First frame | Delay ms |
|---|---|---|---|
{words}

The Step 72 motion rate is 1.00×. Refinement starts at {s['refineMs']:,} ms, send at {s['sendMs']:,} ms, reply at {s['replyMs']:,} ms and settlement at {s['visualSettleMs']:,} ms. The picture holds for {s['videoHoldMs']:,.3f} ms, including {s['videoHoldMs']-s['visualSettleMs']:.3f} ms after settlement.

## Visual review

The preflight covered {layout["frames"]} full-resolution frames in eight chapters. The browser reported {', '.join(layout['fonts'])} for the sampled text. {notes['layout']}

The final MP4 review covered all 76 steps on overview sheets, {len(pics['samples'])} stills captured at full resolution and reviewed in grids and 11 groups of three composer frames. Each group shows the previous frame, the first reveal and the state three frames later. {notes['motion']}

## Locked source SHA-256

{hashes}
"""
    (VROOT/CHECK).write_text(text)
    (QA/'approved-pictures').write_text(notes["pictures"]+'\n')
    print(CHECK,digest(VROOT/CHECK))
    print("Picture review recorded",len(pics["files"]),"PNGs and poster")

if __name__=="__main__":
    report()
