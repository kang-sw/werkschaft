"""Prepare complete chapter auditions and record explicit audio() review decisions."""
from base import *
import base64
import fcntl

def unpack(i,t):
    stem=take(i,t)
    mp3=stem.with_suffix(".mp3")
    chars=load(stem.with_suffix(".json"))
    assert "".join(c["text"] for c in chars)==speech_input(i,t,payload(i,script()["steps"])["input"])
    assert all(a["start"]<=b["start"] for a,b in zip(chars,chars[1:]))
    raw=stem.with_suffix(".f32")
    ff("-i",mp3,"-map","0:a:0","-ar","48000","-ac","2","-f","f32le",raw)
    a=source_pcm(raw)
    n=len(a)//2
    assert n>HZ
    peak=max(map(abs,a))
    clip=sum(abs(v)>=1 for v in a) if peak>=1 else 0
    result=dict(chapter=i,take=t,characters=len(chars),samples=n,seconds=n/HZ,
                sampleRate=HZ,channels=2,peakDbfs=db(peak),clipSamples=clip,
                edgeDbfs=[db(max(map(abs,x))) for x in (a[:192],a[-192:])],
                lastTimestamp=chars[-1]["end"],mp3Sha256=sha(mp3),pcmSha256=sha(raw),
                timestampsSha256=sha(stem.with_suffix(".json")))
    save(QA/(stem.name+".json"),result)
    # Preserve the original MP3, never re-encode full-take auditions.
    (QA/(stem.name+".b64")).write_bytes(base64.b64encode(mp3.read_bytes()))
    print(result)

def clip(raw,name,start_ms,end_ms):
    assert re.fullmatch(r"[a-z0-9_-]+",name)
    assert 0<=start_ms<end_ms and end_ms*384<=raw.stat().st_size
    # Exact PCM extracts, mono lossless WAV at the original sample rate.
    data=ff("-f","f32le","-ar",str(HZ),"-ac","2","-i",raw,"-af",
            f"atrim=start_sample={start_ms*48}:end_sample={end_ms*48},asetpts=PTS-STARTPTS",
            "-ac","1","-c:a","pcm_s16le","-f","wav","-")
    (QA/(name+".b64")).write_bytes(base64.b64encode(data))
    print(name,start_ms,end_ms)

def choose(i,t,note):
    assert not MARK.exists() and note.strip()
    result=load(QA/(take(i,t).name+".json"))
    assert result["clipSamples"]==0 and result["chapter"]==i and result["take"]==t
    result.update(passed=True,review=note)
    save(QA/(cname(i)+".json"),result)

def close():
    baseline()
    with (HERE/"api.lock").open("a") as h:
        fcntl.flock(h,fcntl.LOCK_EX|fcntl.LOCK_NB)
        picks=[load(QA/(cname(i)+".json")) for i in range(1,9)]
        for i,r in enumerate(picks,1):
            stem=take(i,r["take"])
            assert r["chapter"]==i and r["passed"] and r["review"]
            for ext,k in ((".f32","pcmSha256"),(".mp3","mp3Sha256"),(".json","timestampsSha256")):
                assert sha(stem.with_suffix(ext))==r[k]
        result=dict(api=api(),selectedCharacters=sum(x["characters"] for x in picks),selected=picks)
        assert result["selectedCharacters"]==load(HERE/"preflight.json")["characters"]
        save(MARK,result,new=True)
        print("API_DONE",result["api"],result["selectedCharacters"])
        for x in picks:
            print(cname(x["chapter"]),x["take"],x["seconds"],x["review"])

if __name__=="__main__":
    action,*args=sys.argv[1:]
    if action=="decode":
        unpack(*map(int,args))
    elif action=="clip":
        i,t,start,end,name=args
        clip(take(int(i),int(t)).with_suffix(".f32"),name,int(start),int(end))
    elif action=="pass":
        choose(int(args[0]),int(args[1]),args[2])
    elif action=="close":
        close()
    else:
        raise SystemExit("Expected decode, clip, pass or close")
