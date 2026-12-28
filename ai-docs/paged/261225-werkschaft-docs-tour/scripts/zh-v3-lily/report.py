"""Build the production note from the verification record and any actual review notes."""
from stage2 import *

v=read(Q/'verified.json')
assert sha(MP4)==v['hash'] and sha(S/SYNC)==v['manifest']
spec=read(Q/'spectral.json')
pics=read(Q/'picture-frames.json')
assert spec['videoSha']==pics['videoSha']==v['hash']
z=read(S/SYNC)
r=z['steps'][72]
states=read(Q/'dictation.json')
pre=read(Q/'preflight.json')
loud,peak,lra=v['audioR128']
chapters=[]
for c,d in zip(z['chapters'],spec['rows'],strict=True):
    assert c['chapter']==d['chapter']
    chapters.append('| {chapter} | {firstStep}–{lastStep} | {selectedPass} | {characters} | {sourceSeconds:.2f} | {startFrame} | {frameCount} | {videoSeconds:.3f} | '.format(**c)+f"{d['median'][-1]:.4f} |")
words=[]
for w,f in zip(r['voiceSync']['words'],states[1:-1],strict=True):
    words.append(f"| {w['text']} | {w['atMs']} | {f['global']} | {f['ms']-w['atMs']:.3f} |")
notes=''
manual=Q/'review.json'
if manual.is_file():
    m=read(manual)
    assert m['videoSha']==v['hash'] and m['observations']
    notes='\n## Visual review\n\n'+'\n'.join('- '+line for line in m['observations'])+'\n'
api=z['api']
report=f"""# Werkschaft Docs Tour · Simplified Chinese v3 · Production check

**5 min 21.600 s · 8 chapters · 76 steps · 9,648 frames**

Lily narrates in Mandarin. Simplified Chinese captions are on by default. English and Korean are selectable. All three tracks also ship as SRT and WebVTT.

## Delivery

- Full decoding completed without errors. The 1920 × 1080 progressive video runs at 30 fps with a keyframe at each chapter start. Both streams start at zero and end at 321.600 seconds. The MP4 index precedes the media data.
- Offline Chromium rendered the 1280 × 720 deck at device scale 1.5. The player controls and built-in captions stayed hidden. Capture logged no page errors, console errors or external requests. Each step had at least {v['minimumChanges']} distinct consecutive picture runs.
- Two capture workers used x264 High with two encoder threads each, CRF 18, medium preset, 4:2:0 and limited-range BT.709. The assembled picture slices match the chapter encodes. Both poster names contain the same clean JPEG of frame {POSTER_FRAME:,}.
- The stereo AAC-LC stream averages {z['audio']['bitRate']/1000:.3f} kb/s at 48 kHz. Its {v['audioPackets']:,} packets match the mastered AAC, including the priming packet. The 24-bit WAV and decoded MP4 measured {loud:.1f} LUFS, {peak:.1f} dBTP and {lra:.1f} LU range. The eight WAVs concatenate exactly to 15,436,800 stereo sample frames.
- The three extracted mov_text tracks reproduce 76 Chinese, 93 English and 76 Korean cues after line-ending normalization. WebVTT text and timing match. Chinese and Korean use Mandarin step boundaries. English uses Mandarin step and phrase boundaries with the approved English wording.

## Timing and voice

Each chapter uses one uninterrupted read at 1.00×. Only the picture clock accelerates on short beats. The chapter files retain the provider timestamps in seconds and aligned millisecond positions. Step and frame numbers begin at zero.

| Chapter | Steps | Take | Characters | Source s | Start frame | Frames | Cut s | Median spectral distance |
|---|---|---|---|---|---|---|---|---|
{chr(10).join(chapters)}

Chapter 8 contains 73,600 extra silent sample frames at source time 21.270 seconds for the reply. Removing these samples restores the original pre-master PCM byte for byte. The spectral check compares {sum(x['windows'] for x in spec['rows']):,} active windows of 2,048 samples at 20 ms intervals, restarting at the edit. The distance above is 100 times the Euclidean distance between normalized Hann-windowed magnitude spectra of the source and decoded movie. The highest peak within 1 ms of a chapter or edit boundary was {max(max(x['peak']) for x in spec['rows']):.2f} dBFS.

## Dictated request · Step 72

The command appears on entry at frame 8,997. All 179 frames passed the live state checks. Each phrase first appeared within one frame of the measured Mandarin onset. The visual clock stayed at 1.00×.

| Phrase | Onset ms | First visible frame | Delay ms |
|---|---|---|---|
{chr(10).join(words)}

Refinement starts at {r['refineMs']:,} ms, send at {r['sendMs']:,} ms and reply at {r['replyMs']:,} ms. The two-line reply and both chips settle by {r['visualSettleMs']:,} ms, with {r['videoHoldMs']-r['visualSettleMs']:.3f} ms before the next step.

## Checks

Preflight covered all eight chapters and recorded {len(pre['samples'])} frames. It included both sides of the tagline cut, the 410 px request bubble, the lead label, worker context, chat, whiteboard, routing and usage, commit times, lock timeline, dictated reply, closing chips and poster. The movie checks extracted a contact sheet entry for every step and {len(pics['special'])} full-size frames.

Listening checks covered the original takes, all seven joins in the mastered AAC and the dictated request. In chapter 1, 信息 sounds close to the synonymous 讯息 on both takes. Chapter 6 uses take 2 for clearer 待答. The added pause has no audible click or clipping.

OpenRouter supplied Lily through {api['model']}. The {api['calls']} requests used {api['characters']:,} input characters at an estimated cost of USD {api['estimatedUsd']:.5f}.
{notes}
## Locked source SHA-256

"""+'\n'.join('- '+f+' · '+h for f,h in z['sourceHashes'].items())+'\n'
(S/REPORT).write_text(report,encoding='utf8')
print(REPORT,sha(S/REPORT))
