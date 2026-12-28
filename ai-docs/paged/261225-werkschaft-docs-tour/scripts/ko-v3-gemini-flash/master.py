"""Audio only. Normalize at native speed, concatenate sample-exact 24-bit PCM, encode AAC-LC."""
import sys
from pathlib import Path
sys.path.insert(0, str(Path(__file__).resolve().parent))
from base import *
import wave
from align import clearance

TARGET = "loudnorm=I=-16:TP=-2.8:LRA=11:print_format=json"
COMP = "acompressor=threshold=0.09:ratio=1.6:attack=2:release=75:detection=rms"
RAW = ["-ar","48000","-ac","2","-f","f32le"]


def analyze(*args):
    pro = run("ffmpeg","-nostats","-nostdin","-hide_banner","-xerror","-y","-threads","1",
              "-filter_threads","1",*args)
    log = pro.stderr.decode()
    require(not re.search(r"(?i)error while|invalid data|non.monoton|clipping",log), "FFmpeg analysis")
    return log


def ebu(*src, prefix=""):
    log = analyze(*src,"-map","0:a:0","-af",prefix+"ebur128=peak=true:framelog=verbose","-f","null","-")
    summary = log.split("Summary:")[-1]
    return [float(re.search(k+r":\s+(-?\d+\.\d+)",summary)[1]) for k in ("I","Peak","LRA")]


def measured(log):
    return json.loads(log[log.rindex("{"):log.rindex("}")+1])


def normalize(c, headroom=3.2):
    cid = c["id"]
    raw, temp = WORK/(cid+".f32le"), WORK/(cid+"-norm.wav")
    require(c["tempo"]==load(MASTER/c["wordFile"])["timeScale"]==1.0 and digest(raw)==c["readSha256"],
            "Stale or retimed source")
    src = RAW+["-i",raw]
    comp_i = ebu(*src,prefix=COMP+",")[0]
    for attempt in range(4):
        limit = 10**((comp_i+16-headroom)/20)
        require(.0625<=limit<=1, "Limiter outside range")
        guard = f"aresample=192000,alimiter=level=0:limit={limit:.8f}:attack=3:release=45:latency=1,aresample=48000"
        stage = COMP+","+guard+","+TARGET
        m = measured(analyze(*src,"-af",stage,"-f","null","-"))
        if float(m["input_tp"])-float(m["input_i"])-16 > -2.85:
            headroom += .35
            continue
        chain = stage+(":linear=true:measured_I={input_i}:measured_LRA={input_lra}:measured_tp={input_tp}"
                       ":measured_thresh={input_thresh}:offset={target_offset},aresample=48000").format(**m)
        passed = measured(analyze(*src,"-af",chain,"-ar","48000","-ac","2","-c:a","pcm_s24le",temp))
        require(passed["normalization_type"]=="linear", f"Expected linear mode {cid}")
        with wave.open(str(temp)) as w:
            require(w.getnframes()*8==raw.stat().st_size and w.getframerate()==HZ and
                    w.getsampwidth()==3 and w.getnchannels()==2, "Normalized length")
        c.update(peakGuard=guard, normalization="linear", guardHeadroomDb=headroom)
        save(WORK/(cid+"-loudnorm.json"),dict(input=m,output=passed))
        print(cid, "linear", m["input_i"], m["input_tp"], flush=True)
        return temp
    raise ValueError("Peak guard needs inspection "+cid)


def write_pcm(path, pcm):
    require(len(pcm)%6==0, "Stereo PCM24 length")
    with wave.open(str(path),"wb") as w:
        w.setparams((2,3,HZ,0,"NONE",""))
        w.writeframes(pcm)


def write_chapter(c, temp, gain):
    x = ff("-i",temp,"-af",f"volume={gain:.5f}dB","-ac","2","-ar","48000","-f","s24le","-")
    lead, tail = c["leadSamples"], c["tailSamples"]
    require(lead+len(x)//6+tail==c["audioSamples"]==c["frameCount"]*SPF,"Length after gain trim")
    write_pcm(MASTER/c["audioFile"], bytes(lead*6)+x+bytes(tail*6))
    c["gainTrimDb"] = round(gain,5)


def concatenate(z):
    with wave.open(str(MASTER/WAV),"wb") as out:
        out.setparams((2,3,HZ,0,"NONE",""))
        for c in z["chapters"]:
            with wave.open(str(MASTER/c["audioFile"])) as w:
                require(w.getnframes()==c["audioSamples"] and w.getframerate()==HZ and
                        w.getsampwidth()==3 and w.getnchannels()==2, "Chapter master format")
                out.writeframesraw(w.readframes(w.getnframes()))
        require(out.getnframes()==z["totalFrames"]*SPF, "Program length")


def encode(path, dest, n):
    ff("-i",path,"-map","0:a:0","-map_metadata","-1","-ar","48000","-ac","2",
       "-c:a","aac","-aac_coder","fast","-profile:a","aac_low","-b:a","192k",
       "-movie_timescale","48000","-movflags","+faststart","-metadata:s:a:0","language=kor",dest)
    p = probe(dest)
    require(p["codec_name"]=="aac" and p["profile"]=="LC" and int(p["sample_rate"])==HZ and
            p["channels"]==2 and int(p["start_pts"])==0 and p["time_base"]=="1/48000"
            and abs(int(p["duration_ts"])-n)<1024, "AAC clock/format")
    return p


def program(z):
    levels = {}
    for c in z["chapters"]:
        temp = normalize(c)
        write_chapter(c,temp,0.0)
        e = ebu("-i",MASTER/c["audioFile"])
        levels[c["id"]] = [temp,-16-e[0]]
    trim = 0.0
    for trial in range(5):
        for c in z["chapters"]:
            cid = c["id"]
            temp, correction = levels[cid]
            write_chapter(c,temp,correction+trim)
        concatenate(z)
        n = z["totalFrames"]*SPF
        p = encode(MASTER/WAV,MASTER/AAC,n)
        q, a = [ebu("-i",MASTER/f) for f in (WAV,AAC)]
        print("WAV",q,"AAC",a,"trim",trim,flush=True)
        if q[0]!=-16.0 or a[0]!=-16.0:
            trim += round(-16-(q[0]+a[0])/2,3)
            continue
        high = []
        for c in z["chapters"]:
            path = MASTER/c["audioFile"]
            c["aacFile"] = str(Path(c["audioFile"]).with_suffix(".m4a"))
            dest = MASTER/c["aacFile"]
            encode(path,dest,c["audioSamples"])
            before, after = ebu("-i",path), ebu("-i",dest)
            c.update(ebuLufsTruePeakLra=before, aacEbuLufsTruePeakLra=after)
            if max(before[1],after[1]) > -2.4:
                high.append(c)
            print(c["id"],before,after,flush=True)
        if not high and max(q[1],a[1])<=-2.3:
            z["audio"] = dict(masterWavEbuLufsTruePeakLra=q, aacEbuLufsTruePeakLra=a,
                    source="Eight continuous Korean Aoede chapter reads at native speed.",
                    processing=COMP+",[chapter peakGuard],"+TARGET.split(":print")[0]+":linear=true",
                    sampleRateHz=HZ, channels=2, bitDepth=24, mp4Codec="AAC-LC", targetBitrate=192000,
                    encoder="FFmpeg native AAC, fast coder", bitrate=int(p["bit_rate"]),
                    aacDurationSamples=int(p["duration_ts"]), masterWav=WAV, aacFile=AAC)
            return
        for c in high:
            temp = normalize(c,c["guardHeadroomDb"]+.5)
            write_chapter(c,temp,0)
            levels[c["id"]] = [temp,-16-ebu("-i",MASTER/c["audioFile"])[0]]
    raise ValueError("Inspect loudness or decoded peaks before proceeding")


if __name__=="__main__":
    clearance()
    z = load(WORK/"locked.json")
    require(z["totalFrames"]==sum(c["frameCount"] for c in z["chapters"]), "Total frames")
    program(z)
    save(MASTER/SYNC,z)
