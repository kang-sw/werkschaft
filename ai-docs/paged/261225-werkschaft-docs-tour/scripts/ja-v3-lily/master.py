"""Beat 3 audio-only mastering, single process, 48 kHz sample clock."""
from base import *

INPUT=["-f","f32le","-ar","48000","-ac","2"]
PCM=["-f","s24le","-ar","48000","-ac","2"]
NORMAL="loudnorm=I=-16:TP=-2.8:LRA=11:print_format=json"
COMP="acompressor=threshold=0.09:ratio=1.6:attack=2:release=75:detection=rms"

def execute(*args):
    proc=sp.run(["ffmpeg","-nostats","-nostdin","-hide_banner","-y","-threads","1",
                 "-filter_threads","1",*args],stdout=sp.DEVNULL,stderr=sp.PIPE,text=True)
    if proc.returncode:
        raise RuntimeError(proc.stderr[-1200:])
    return proc.stderr

def measure(*args):
    info=execute(*args)
    return json.loads(info[info.rindex("{"):info.rindex("}")+1])

def ebu(file):
    info=execute("-i",file,"-map","0:a:0","-af","ebur128=peak=true:framelog=verbose","-f","null","-")
    log=info.split("Summary:")[-1]
    return [float(re.search(k+r":\s+(-?\d+\.\d+)",log)[1]) for k in ("I","Peak","LRA")]

def normalize(c):
    name=c["id"]
    raw=HERE/(name+".read.f32")
    dest=HERE/(name+".norm.s24")
    assert raw.stat().st_size==8*(c["audioSamples"]-c["leadSamples"]-c["tailSamples"])
    assert c["tempo"]==load(MASTER/c["characterFile"])["timeScale"]==1
    read=INPUT+["-i",raw,"-af"]
    pre=measure(*read,COMP+","+NORMAL,"-f","null","-")
    limit=float(pre["input_i"])+16-3.25
    for _ in range(4):
        threshold=min(1,10**(limit/20))
        guard=(f"aresample=192000,alimiter=level=0:limit={threshold:.8f}:attack=3:"
               "release=45:latency=1,aresample=48000")
        first=COMP+","+guard+","+NORMAL
        m=measure(*read,first,"-f","null","-")
        projected=float(m["input_tp"])-float(m["input_i"])-16
        if projected<=-2.95:
            break
        limit-=projected+3.25
    else:
        raise ValueError((name,"peak guard",projected))
    second=first+(":linear=true:measured_I={input_i}:measured_LRA={input_lra}:"
                  "measured_tp={input_tp}:measured_thresh={input_thresh}:offset={target_offset},"
                  "aresample=48000").format(**m)
    report=measure(*read,second,*PCM,dest)
    assert report["normalization_type"]=="linear",(name,report)
    assert dest.stat().st_size//6==raw.stat().st_size//8
    c.update(peakGuard=guard,normalizationType="linear",loudnormMeasurement=m)
    print(name,"linear",report["output_i"],report["output_tp"],flush=True)
    return min(-16-float(report["output_i"]),-2.75-float(report["output_tp"]))

def inspect(path,n,aac=False):
    streams=probe(path)
    assert len(streams)==1
    s=streams[0]
    assert s["codec_type"]=="audio" and s["channels"]==2 and s["sample_rate"]=="48000"
    assert s["time_base"]=="1/48000" and int(s["duration_ts"])==n,(path,s["duration_ts"],n)
    if aac:
        assert s["codec_name"]=="aac" and s["profile"]=="LC" and float(s["start_time"])==0
    else:
        assert s["codec_name"]=="pcm_s24le"
    return int(s["bit_rate"])

def write_chapter(c,gain,joined):
    src=HERE/(c["id"]+".norm.s24")
    x=ff(*PCM,"-i",src,"-af",f"volume={gain}dB",*PCM,"-")
    buf=bytes(c["leadSamples"]*6)+x+bytes(c["tailSamples"]*6)
    assert len(buf)==c["audioSamples"]*6
    joined.write(buf)
    ff(*PCM,"-i","pipe:0","-c:a","pcm_s24le",MASTER/c["audioFile"],feed=buf)
    c.update(gainTrimDb=gain)

def run():
    go_lock()
    z=load(SYNC)
    ch=z["chapters"]
    gains=[normalize(c) for c in ch]
    n=z["totalFrames"]*SPF
    wav=MASTER/WAV
    aac=MASTER/AAC
    tmp=HERE/"joined.s24"
    trim=0
    for attempt in range(5):
        with tmp.open("wb") as joined:
            for c,g in zip(ch,gains):
                write_chapter(c,round(g+trim,4),joined)
        assert tmp.stat().st_size==6*n
        ff(*PCM,"-i",tmp,"-c:a","pcm_s24le",wav)
        # Keep encoder priming metadata and use a sample-accurate MP4 movie timescale.
        ff("-i",wav,"-map","0:a:0","-c:a","aac","-aac_coder","fast","-profile:a","aac_low",
           "-b:a","192k","-ar","48000","-ac","2","-movie_timescale","48000",
           "-metadata:s:a:0","language=jpn",aac)
        inspect(wav,n)
        bit_rate=inspect(aac,n,True)
        q,r=ebu(wav),ebu(aac)
        print("master",trim,"PCM",q,"AAC",r,"bps",bit_rate,flush=True)
        if q[0]==r[0]==-16 and max(q[1],r[1])<=-2.3:
            break
        assert max(q[1],r[1])<=-2.3,"Peak needs more guard"
        trim+=round(-16-(q[0]+r[0])/2,3)
    else:
        raise RuntimeError("Master levels out of range")
    for c in ch:
        p=MASTER/c["audioFile"]
        inspect(p,c["audioSamples"])
        c["ebuLufsTruePeakLra"]=ebu(p)
        assert c["ebuLufsTruePeakLra"][1]<=-2.3
        c["audioSha256"]=sha(p)
        print(c["id"],c["ebuLufsTruePeakLra"])
    z["audio"]=dict(masterWavEbuLufsTruePeakLra=q,aacEbuLufsTruePeakLra=r,
                    source="Eight continuous Lily takes, Japanese at native speed.",
                    processing=COMP+",[chapter peakGuard],"+NORMAL.split(":print")[0]+":linear=true",
                    sampleRateHz=HZ,channels=2,bitDepth=24,samples=n,tempo=1.0,
                    encoder="FFmpeg native AAC, fast coder",mp4Codec="AAC-LC",targetBitRate=192000,
                    measuredBitRate=bit_rate,wavFile=WAV,wavSha256=sha(wav),
                    aacFile=AAC,aacSha256=sha(aac),pcmSha256=sha(tmp))
    save(SYNC,z)

if __name__=="__main__":
    run()
