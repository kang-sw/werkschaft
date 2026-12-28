"""Build a production check from the completed capture, QA and final mux."""
from stage2 import *
proof=load(CHECKS/"verified.json")
audit=load(CHECKS/"spectral.json")
pref=load(CHECKS/"preflight.json")
meta=load(DRAFT/SYNC.name)
assert sha(OUT)==proof["hash"]==audit["hash"]
assert sha(DRAFT/SYNC.name)==proof["manifest"]
assert len(audit["chapters"])==8
assert all(row["median"][-1]<2 for row in audit["chapters"])
audio=meta["audio"]
v=meta["video"]
take_summary=load(MARK)
assert all(q["passed"] for q in take_summary["selected"])
lines=[
    "# Werkschaft Docs Tour · Japanese v3 · Production check",
    "",
    "**6 min 14.600 s · 8 chapters · 76 steps · 2,155 Japanese speech characters**",
    "",
    "The movie pairs Lily’s Japanese narration with default Japanese captions and selectable English and Korean tracks. Each track also ships in SRT and WebVTT. Both poster names refer to the same 1920 × 1080 JPEG from frame 11,232.",
    "",
    "## Movie and playback",
    "",
    f"- Offline headless Chromium rendered a 1280 × 720 viewport at device scale 1.5. The capture hid the HUD and built-in captions. No external requests, page errors or console errors were recorded. Each step contained at least {proof['minMotion']} consecutive picture runs.",
    f"- The full movie decoded successfully. The {proof['videoPackets']:,} frames run at 30 fps with chapter keyframes, a leading MP4 index and progressive H.264 High 4:2:0 video in TV-range BT.709. The encoder used x264 CRF 18 with the medium preset and two threads.",
    f"- Video and audio start at zero and end at 374.600 s. The {proof['audioPackets']:,} AAC-LC packets match the locked stereo 48 kHz master and average {audio['bitRate']/1000:.3f} kb/s against a 192 kb/s target.",
    f"- The 24-bit WAV and decoded movie each measured −16.0 LUFS, −3.3 dBTP and 3.0 LU range. The eight chapter WAVs concatenate exactly to the {audio['samples']:,} stereo sample frames of the master.",
    "- Extraction of the three mov_text streams reproduced 108 Japanese, 93 English and 76 Korean SRT cues with identical timings and text after line-ending normalization. English and Korean retain the approved English v3 wording. WebVTT text and timing agree with SRT.",
    "",
    "## Timing and narration",
    "",
    "Each chapter uses one continuous take at 1.00×. Only the visual motion clock accelerates on steps 6, 35, 36 and 37. Frame and step numbers start at zero. Character files retain provider timestamps and the selected spelling alongside the approved text. Each final provider timestamp overran the decoded take by 80 ms and was clamped.",
    "",
    "| Chapter | Steps | Take | Characters | Source s | Start frame | Frames | Cut s | Median spectral distance |",
    "|---|---|---|---|---|---|---|---|---|",
]
for c,q in zip(chapters,audit["chapters"]):
    lines.append(f"| {c['chapter']} | {c['firstStep']}–{c['lastStep']} | {c['selectedPass']} | {c['sourceApiChars']} | {c['sourceSeconds']:.2f} | {c['startFrame']} | {c['frameCount']} | {c['videoSeconds']:.3f} | {q['median'][-1]:.4f} |")
lines.extend([
    "",
    "The eight selected reads total 367.200 s. Equivalent kana in chapters 4 and 8 preserved the Japanese pronunciation of the product name. Japanese particles and phonetic spelling keep tier labels and provider names in the Japanese speech rhythm. The narrator reads コミットのグラフ and ウィキのページ in chapter 8. The visible labels and subtitle wording are unchanged.",
    "",
    "The RMS compressor used a threshold of 0.09, a ratio of 1.6, a 2 ms attack and a 75 ms release. Delay-compensated peak limiting at 192 kHz preceded linear two-pass loudness normalization. The only internal addition was 73,600 silent stereo sample frames after step 72 at sample 1,282,589 of chapter 8. The original seam measured −105.99 dBFS.",
    "",
    f"The comparison used {sum(x['windows'] for x in audit['chapters']):,} active Hann-weighted windows of 2,048 samples at 20 ms intervals, restarting at each side of the silence insertion. The table shows median Euclidean distance between unit-normalized source and decoded AAC magnitude spectra multiplied by 100. Peak level within 1 ms of chapter boundaries and both splice edges reached at most {max(max(x['peaks']) for x in audit['chapters']):.2f} dBFS.",
    "",
    "## Step 72",
    "",
    "The command prefix is present at frame 10,469. The seven spans appeared on their first frame after each measured onset. Live state checks covered all 193 frames at 1.00×, including refining at 4,492 ms, send at 4,932 ms and reply at 5,192 ms. The reply settled by 5,992 ms with 441.333 ms remaining.",
    "",
    "| Span | Measured onset in step (ms) | First visible frame |",
    "|---|---|---|",
])
for w,f in zip(r72["voiceSync"]["words"],meta["steps"][72]["wordAppearanceFrames"]):
    lines.append(f"| {w['text']} | {w['atMs']} | {f} |")
lines.extend(["","## Preflight measurements","","| Element | Width in CSS pixels | Available |","|---|---|---|"])
for label in ("technical","phrase-7","routing","request-22","request-23"):
    item=pref["measurements"][label]
    lines.append(f"| {label} | {item['width']:.2f} | {item['available']} |")
lines.extend(["","The Japanese tagline matched across the cut at steps 39 and 40. The 質問 title and final logo were visible within the viewport.",""])
review=CHECKS/"review.json"
if review.exists():
    notes=load(review)
    assert notes["hash"]==proof["hash"]
    lines.extend(["## Picture and listening review","",*notes["observations"],""])
lines.extend(["OpenRouter supplied Lily through elevenlabs/eleven-v4. The original 14 calls and seven additional calls used 5,323 characters for an estimated $0.42584. The pronunciation revision accounted for $0.11984 across three short probes and four full chapter reads.","","## Locked deck SHA-256",""])
lines.extend(f"- {f} · {h}" for f,h in source["deck"].items())
(DRAFT/"production-check.md").write_text("\n".join(lines)+"\n")
print("Report prepared",sha(DRAFT/"production-check.md"))
