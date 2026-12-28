"""Beat 3 only. Check every staged artifact, back up four sources and install."""
from base import *
import lock
import master
import subtitles

def verify():
    signed=go_lock()
    z=load(SYNC)
    assert signed["api"]==z["api"]
    assert z["documentSha256"]==sha(STAGE/LOCKFILES[3])==sha(STAGE/LOCKFILES[2])
    assert z["voiceoverScriptSha256"]==sha(STAGE/LOCKFILES[0])
    assert z["narrationManifestSha256"]==sha(STAGE/LOCKFILES[1])
    lock.check((STAGE/LOCKFILES[3]).read_text(),load(STAGE/LOCKFILES[1]),load(STAGE/LOCKFILES[0]),z,syntax=True)
    a=z["audio"]
    files={WAV,AAC,SYNC.name}
    assert a["wavSha256"]==sha(MASTER/WAV) and a["aacSha256"]==sha(MASTER/AAC)
    for key in ("masterWavEbuLufsTruePeakLra","aacEbuLufsTruePeakLra"):
        assert a[key][0]==-16 and a[key][1]<=-2.3
    assert a["samples"]==z["totalFrames"]*SPF
    master.inspect(MASTER/WAV,a["samples"])
    master.inspect(MASTER/AAC,a["samples"],True)
    joined=hashlib.sha256()
    by_step={}
    for i,c in enumerate(z["chapters"],1):
        assert c["tempo"]==1 and c["normalizationType"]=="linear"
        assert sha(MASTER/c["audioFile"])==c["audioSha256"]
        samples=ff("-i",MASTER/c["audioFile"],"-f","s24le","-")
        assert len(samples)==c["audioSamples"]*6
        joined.update(samples)
        files.update([c["audioFile"],c["characterFile"]])
        ch=load(MASTER/c["characterFile"])
        assert ch["steps"]==group(i,z["steps"])
        assert ch["timeScale"]==1 and c["sourceApiChars"]==len(ch["characters"])
        assert all(0<=v["startMs"]<=v["endMs"]<=frame_ms(c["endFrame"]) for v in ch["characters"])
        assert c["audioSamples"]==(c["sourceSamples"]+c["leadSamples"]+c["tailSamples"]+
                                  sum(p["addedSamples"] for p in c["pauseEdits"]))
        for j in range(c["firstStep"],c["lastStep"]+1):
            by_step[j]=ch["characters"]
    assert joined.hexdigest()==a["pcmSha256"]
    master_digest=hashlib.sha256()
    with sp.Popen(["ffmpeg","-nostdin","-v","error","-i",MASTER/WAV,"-f","s24le","-"],stdout=sp.PIPE) as proc:
        for data in iter(lambda:proc.stdout.read(256*1024),b""):
            master_digest.update(data)
        assert proc.wait()==0
    assert master_digest.digest()==joined.digest()
    tracks=subtitles.tracks(z["steps"],by_step)
    for lang,cues in tracks.items():
        for ext in ("srt","vtt"):
            path=MASTER/f"werkschaft-tour-ja-{lang}.{ext}"
            assert path.read_text()==subtitles.render(cues,ext=="vtt")
            files.add(path.name)
    assert COMPANION.read_text()==subtitles.render(subtitles.companion(),True)
    assert len(files)==25 and files=={str(p.relative_to(MASTER)) for p in MASTER.rglob("*") if p.is_file()}
    return z,{name:sha(MASTER/name) for name in sorted(files)}

def install():
    z,hashes=verify()
    assert not V.exists() and not V.is_symlink() and not B.is_symlink()
    assert HERE.stat().st_dev==D.stat().st_dev and T.resolve()==T and D.resolve()==D
    before=load(HERE/"inputs.json")
    staged=HERE/"deploy"
    for f in LOCKFILES:
        path=staged/f
        path.parent.mkdir(parents=True,exist_ok=True)
        shutil.copyfile(STAGE/f,path)
        path.chmod((D/f).stat().st_mode&0o777)
        assert sha(path)==sha(STAGE/f)
    out=HERE/"delivery"
    for f,h in hashes.items():
        path=out/f
        path.parent.mkdir(parents=True,exist_ok=True)
        shutil.copyfile(MASTER/f,path)
        assert sha(path)==h
    baseline()
    for f in LOCKFILES:
        path=B/f
        assert path.resolve()==path
        path.parent.mkdir(parents=True,exist_ok=True)
        if not path.exists():
            with path.open("xb") as dst,(D/f).open("rb") as src:
                shutil.copyfileobj(src,dst)
        assert sha(path)==sha(D/f)==before["deck-ja-v3/"+f]
    baseline()
    assert not V.exists() and not V.is_symlink()
    for f in LOCKFILES:
        assert sha(D/f)==sha(B/f) and not (D/f).is_symlink()
        (staged/f).replace(D/f)
    out.rename(V)
    after=snapshot()
    for f in LOCKFILES:
        key="deck-ja-v3/"+f
        assert after[key]==sha(STAGE/f) and before[key]==sha(B/f)
        before[key]=after[key]
    assert before==after
    assert all(sha(V/f)==h for f,h in hashes.items())
    report=dict(frames=z["totalFrames"],duration=z["durationSeconds"],audio=z["audio"],api=z["api"],
                chapters=[c["frameCount"] for c in z["chapters"]],step72=z["steps"][72],
                tracks=z["subtitleTracks"],files=hashes,deck={f:sha(D/f) for f in LOCKFILES},
                companionSha256=sha(COMPANION))
    save(HERE/"stage1-report.json",report)
    print("STAGE1_COMPLETE",dump(report))

if __name__=="__main__":
    if sys.argv[1:]==["GO_STAGE2_CH0708","install"]:
        from stage2_publish import publish
        publish()
    elif sys.argv[1:]==["GO_LOCK","install"]:
        install()
    else:
        print("Verified draft",len(verify()[1]),"files")
