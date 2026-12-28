"""Verify exact program timing, captions, audio, backups and output hashes for Stage 1."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
import argparse, wave
import align, lock, master, subtitles


def validate(root, z, source, remeasure=False):
    _, _, v = inputs(source)
    require(z["status"]=="draft" and z["fps"]==30 and z["audioRate"]==HZ and z["samplesPerFrame"]==SPF and
            len(z["steps"])==76 and len(z["chapters"])==8, "Program geometry")
    n = z["totalFrames"]*SPF
    require(z["durationSeconds"]==z["totalFrames"]/FPS, "Program clock")
    files = {WAV,AAC,SYNC}
    marks = {}
    with wave.open(str(root/WAV)) as full:
        require(full.getnframes()==n and full.getframerate()==HZ and full.getsampwidth()==3 and
                full.getnchannels()==2, "Master format")
        for i, c in enumerate(z["chapters"]):
            names = [c[k] for k in ("audioFile","aacFile","wordFile")]
            require(names==[f"chapters/{IDS[i]}.{ext}" for ext in ("wav","m4a","json")], "File list")
            files.update(names)
            data = load(root/c["wordFile"])
            require(c["tempo"]==data["timeScale"]==1 and c["normalization"]=="linear" and
                    data["sourceSha256"]==c["sourceSha256"] and data["alignmentSha256"]==c["alignmentSha256"],
                    "Alignment references")
            require(c["startFrame"]*SPF==full.tell() and c["audioSamples"]==c["frameCount"]*SPF==
                    c["sourceSamples"]*2+c["leadSamples"]+c["tailSamples"]+sum(e["addedSamples"] for e in c["pauseEdits"]),
                    "Sample budget")
            with wave.open(str(root/c["audioFile"])) as ch:
                buf = ch.readframes(ch.getnframes())
                require(len(buf)==c["audioSamples"]*6 and buf==full.readframes(c["audioSamples"]) and
                        not any(buf[:6*c["leadSamples"]]) and not any(buf[-6*c["tailSamples"]:]),"PCM join")
            for metric in ("ebuLufsTruePeakLra","aacEbuLufsTruePeakLra"):
                require(c[metric][1]<=-2.3, "Chapter true peak")
            prev = c["startFrame"]*SPF
            for cue in data["cues"]:
                shift = sum(e["addedSamples"] for e in c["pauseEdits"] if e["afterStep"]<cue["step"])
                for pos in ("Start","End"):
                    require(cue[pos.lower()+"Sample"]==c["voiceOffsetSamples"]+shift+cue["source"+pos+"Ms"]*48,
                            "Changed source time")
                require(prev<=cue["startSample"]<cue["endSample"]<=c["endFrame"]*SPF and
                        cue["key"] not in marks, "Cue sequence")
                marks[cue["key"]] = cue
                prev = cue["endSample"]
            require(full.tell()==c["endFrame"]*SPF, "End frame")
        require(full.tell()==n, "Program concatenation")
    for s in z["steps"]:
        g = [x for x in marks.values() if x["step"]==s["step"]]
        require(s["speechStartMs"]==g[0]["startMs"] and s["speechEndMs"]==g[-1]["endMs"], "Speech timing")
    words = [r for r in marks.values() if r["step"]==72]
    s = z["steps"][72]
    for r,w in zip(words,s["voiceSync"]["words"],strict=True):
        visible = s["startFrame"]+w["atMs"]*FPS//1000+1
        require(visible==r["firstVisibleFrame"] and w["text"]==r["spokenKo"] and
                0<visible*SPF-r["startSample"]<=SPF, "Step 72 frame precision")
    tracks, captions = subtitles.render(v,marks,round(n/48))
    require(tracks==z["subtitleTracks"], "Subtitle tracks")
    for name, body in captions.items():
        require((root/name).read_bytes()==body, "Caption drift")
        files.add(name)
    for path, field in ((WAV,"masterWavEbuLufsTruePeakLra"),(AAC,"aacEbuLufsTruePeakLra")):
        expected = z["audio"][field]
        require(expected[0]==-16 and expected[1]<=-2.3, "Master bounds")
        if remeasure:
            require(master.ebu("-i",root/path)==expected, "Master measurement drift")
    require({str(p.relative_to(root)) for p in root.rglob("*") if p.is_file()}==files, "Unexpected Stage 1 files")
    return {p:digest(root/p) for p in sorted(files)}


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--install",action="store_true")
    a = p.parse_args()
    ledger = align.clearance()
    z = load(MASTER/SYNC)
    require(z["api"]==ledger["api"] and all(c["sourceSha256"]==ledger["selected"][c["id"]]["sourceSha256"]
            for c in z["chapters"]), "Stale selected takes")
    hashes = validate(MASTER,z,DECK,remeasure=True)
    print(z["totalFrames"],z["durationSeconds"],z["audio"])
    if not a.install:
        print("Validated in scratch. No publishing.")
        return
    require(not OUTPUT.exists() and not OUTPUT.is_symlink() and OUTPUT.parent.resolve()==TOUR, "Output collision")
    require((ROOT/"checked-master").read_text().strip()==hashes[SYNC], "Listen to joins/edits and verify master first")
    lock.install(z)
    OUTPUT.mkdir()
    for name in hashes:
        path = OUTPUT/name
        path.parent.mkdir(exist_ok=True)
        with (MASTER/name).open("rb") as src, path.open("xb") as dest:
            shutil.copyfileobj(src,dest)
    require(validate(OUTPUT,load(OUTPUT/SYNC),BACKUP)==hashes, "Published hashes mismatch")
    result = dict(outputs=hashes,deck={p:digest(DECK/p) for p in PINS},backup=PINS)
    save(ROOT/"stage1-hashes.json",result)
    print(json.dumps(result,indent=2))


if __name__=="__main__":
    main()
