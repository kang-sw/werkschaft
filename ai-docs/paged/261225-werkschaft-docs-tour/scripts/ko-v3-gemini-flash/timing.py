"""Build the 30 fps schedule from reviewed, take-local PCM sample positions."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
import array
import align, qa, subtitles


def ms(samples):
    return round(samples/48)


def frame_ms(frame):
    return ms(frame*SPF)


def schedule(rows, cues, source_samples, origin, lead=5):
    """EN v3 visual clock convention. Extend only the Step 72 quiet gap. End frames are exclusive."""
    starts, pauses, groups = [], [], {}
    shift = lead*SPF
    for j, r in enumerate(rows):
        i = r["step"]
        local = [dict(key=c["key"], step=i, spokenKo=c["spokenKo"],
                      sourceStartMs=c["startMs"], sourceEndMs=c["endMs"],
                      startSample=shift+c["startMs"]*48, endSample=shift+c["endMs"]*48)
                 for c in cues if c["step"]==i]
        require(local, f"Missing step {i}")
        groups[i] = local
        preferred = {33:360, 65:260, 75:280}.get(i, 180)
        start = round((local[0]["startSample"]-preferred*48)/SPF) if j else 0
        if i==73:
            prev = groups[72]
            # Minimum whole-frame extension for a settled reply and 400 ms stillness.
            minimum = math.ceil((prev[-1]["startSample"]+(2180+400+1)*48)/SPF)
            n = max(0,minimum-start)*SPF
            if n:
                pauses.append(dict(afterStep=72, addedSamples=n,gapStartMs=prev[-1]["sourceEndMs"],
                                   gapEndMs=local[0]["sourceStartMs"]))
                shift += n
                start += n//SPF
                for c in local:
                    c["startSample"] += n
                    c["endSample"] += n
        starts.append(start)
    raw_end = shift+source_samples
    end = math.ceil((raw_end+(1270 if rows[-1]["step"]==75 else 445)*48)/SPF)
    starts.append(end)
    steps = []
    for r, u, v in zip(rows, starts[:-1], starts[1:], strict=True):
        i = r["step"]
        g = groups[i]
        for c in g:
            for key in ("start","end"):
                c[key+"Sample"] += origin*SPF
                c[key+"Ms"] = ms(c[key+"Sample"])
        start = origin+u
        count = v-u
        visual = dict(step=i, chapter=r["chapter"], localStep=r["localStep"], ko=r["ko"], en=r["en"],
                      nominalHoldMs=r["defaultHoldMs"], visualSettleMs=r["settleMs"],
                      speechStartMs=g[0]["startMs"], speechEndMs=g[-1]["endMs"],
                      startFrame=start, endFrame=origin+v, frameCount=count,
                      videoHoldMs=round(count*1000/FPS, 3), motionRate=1.0)
        if i==72:
            words = []
            require(len(g)==11, "Dictation count")
            for c, word in zip(g, r["voiceSync"]["words"], strict=True):
                require(word["text"]==c["spokenKo"], "Dictation order")
                delta = c["startSample"]-start*SPF
                # Driver uses strict >. Retain the first post-onset frame after ms quantization.
                at = min((q for q in range(ms(delta)-1, ms(delta)+2)
                          if q*48//SPF==delta//SPF), key=lambda q:abs(q*48-delta))
                visible = start+at*48//SPF+1
                require(0 < visible*SPF-c["startSample"] <= SPF, "Dictation exceeds one frame")
                c.update(atMs=at, firstVisibleFrame=visible, displayDelaySamples=visible*SPF-c["startSample"])
                words.append(dict(text=word["text"], atMs=at))
            require(all(a["firstVisibleFrame"]<b["firstVisibleFrame"] for a,b in zip(g,g[1:])), "Collapsed word")
            ref = words[-1]["atMs"]+680
            snd, rep = ref+440, ref+700
            visual.update(voiceSync=dict(prefix=r["voiceSync"]["prefix"], words=words), refineMs=ref,
                          sendMs=snd, replyMs=rep, visualSettleMs=rep+800)
            require(count*SPF >= (visual["visualSettleMs"]+400)*48, "Insufficient reply hold")
        else:
            margin = 50 if i<16 else 180
            visual["motionRate"] = round(max(1.,(r["settleMs"]+margin)*48/((count-1)*SPF)),6)
        require(count>=11 and (count-1)*SPF*visual["motionRate"] >= visual["visualSettleMs"]*48 and
                start*SPF <= g[0]["startSample"] < g[-1]["endSample"] <= (origin+end)*SPF,
                f"Visual settle or speech out of bounds at {i}")
        steps.append(visual)
    return steps, [x for g in groups.values() for x in g], pauses, end, end*SPF-raw_end


def insert_zeros(raw, edits, choices):
    """Splice digital silence only between reviewed speech regions and audit reversibility."""
    f = array.array("f", raw)
    require(sys.byteorder=="little" and len(f)%2==0, "Expected f32le stereo")
    out = bytearray()
    prev = 0
    for edit in edits:
        a, b = edit["gapStartMs"]*48, edit["gapEndMs"]*48
        i = edit["afterStep"]
        override = choices.get(str(i))
        if override is None:
            candidates = range(a+96, b-95, 24)
        else:
            candidates = [round(override*48)]
        def score(t):
            return max(map(abs,f[t*2-96:t*2+96])), abs(t-(a+b)/2)
        require(len(candidates)>0, f"Inspect gap after step {i} at {a/48}-{b/48} ms")
        t = min(candidates,key=score)
        peak = score(t)[0]
        require(prev<=a<=t<=b and peak<=0.000125, f"Inspect cut after {i} at {t/48} ms, peak {peak}")
        edit.update(peakWindowMs=1, sourceSample=t, sourceSeconds=t/HZ, peakDbfs=round(20*math.log10(max(peak,1e-10)),2))
        out.extend(raw[prev*8:t*8])
        out.extend(b"\0"*(edit["addedSamples"]*8))
        prev = t
    out.extend(raw[prev*8:])
    undo = out.copy()
    for e in edits:
        del undo[e["sourceSample"]*8:(e["sourceSample"]+e["addedSamples"])*8]
    require(undo==raw, "PCM integrity after removing zero padding")
    return out


def build():
    ledger = align.clearance()
    _, _, v = inputs()
    units, _ = subtitles.template(v)
    cfg = load(ROOT/"overrides.json")
    jobs = plan(v)
    frame, chapters, steps, marks = 0, [], [], {}
    for cid, c in jobs.items():
        opts = cfg[cid]
        a = align.analyze(cid, units, opts)
        require(a["reviewed"], f"Complete listening review of {cid}")
        path, r = qa.selected(cid)
        rows = v["steps"][c["firstStep"]:c["lastStep"]+1]
        group, cues, pauses, count, tail = schedule(rows,a["cues"],r["decodedSamples"],frame)
        print(cid, count, "frames", pauses, flush=True)
        raw = pinned(path/"dry.f32le",r["decodedSha256"])
        pcm = insert_zeros(raw, pauses, opts.get("cutsMs",{}))
        (WORK/(cid+".f32le")).write_bytes(pcm)
        length = len(pcm)//8
        require(length+5*SPF+tail==count*SPF, "Chapter length")
        wordfile = f"chapters/{cid}.json"
        save(MASTER/wordfile, dict(chapter=c["chapter"], sourceSha256=r["sourceSha256"],
             alignmentSha256=a["alignmentSha256"], timeScale=1.0, sourceUnit="chapter milliseconds before padding",
             timelineUnit="absolute 48 kHz sample frames and milliseconds", pauseEdits=pauses, cues=cues))
        ch = dict(id=cid, chapter=c["chapter"], firstStep=c["firstStep"], lastStep=c["lastStep"],
                  startFrame=frame, endFrame=frame+count, frameCount=count, startSeconds=frame/FPS,
                  videoSeconds=count/FPS, nominalMs=sum(q["defaultHoldMs"] for q in rows),
                  sourceSeconds=r["seconds"], voiceSeconds=length/HZ, voiceOffsetSamples=(frame+5)*SPF,
                  leadSamples=5*SPF, tailSamples=tail, audioSamples=count*SPF, sourceSamples=r["frames"],
                  sourceRate=RATE, sourceSha256=r["sourceSha256"], alignmentSha256=a["alignmentSha256"],
                  readSha256=sha(pcm), pauseEdits=pauses, tempo=1.0, selectedPass=r["attempt"],
                  apiChars=[t["characters"] for t in ledger["calls"] if t["id"]==cid],
                  wordFile=wordfile, audioFile=f"chapters/{cid}.wav")
        chapters.append(ch)
        steps.extend(group)
        marks.update({c["key"]:c for c in cues})
        frame += count
    require([r["step"] for r in steps]==list(range(76)) and
            all(a["endFrame"]==b["startFrame"] for a,b in zip(steps,steps[1:])), "Timeline coverage")
    tracks, files = subtitles.render(v, marks, frame_ms(frame))
    for name, content in files.items():
        (MASTER/name).write_bytes(content)
    z = dict(revision="ko-v3-gemini-flash", status="draft", sourceRevision="3.0", sourceDocumentSha256=DOC,
             fps=FPS, totalFrames=frame, durationSeconds=frame/FPS, nominalMs=v["stats"]["totalHoldMs"],
             audioRate=HZ, samplesPerFrame=SPF, api=ledger["api"], chapters=chapters, steps=steps,
             subtitleTracks=tracks)
    save(WORK/"timing.json", z)
    print(frame, frame/FPS, steps[72])


if __name__=="__main__":
    build()
