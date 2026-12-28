"""Verify all streams, all timestamps, chapter/sample contracts, subtitles and payloads."""
import sys
from pathlib import Path
sys.path.insert(0,str(Path(__file__).resolve().parent))
from video import *
from validate_frames import dictation
from fractions import Fraction
from mux import payload

def packets(file,stream,hashes=False):
    flags=['-show_data_hash','sha256'] if hashes else []
    return probev(file,'-select_streams',stream,'-show_packets',*flags,'-show_entries',
                  'packet=data_hash,pts,dts,duration,flags',)['packets']

def atoms(file):
    result={}
    with file.open("rb") as f:
        while f.tell()<file.stat().st_size:
            start=f.tell()
            size,kind=struct.unpack(">I4s",f.read(8))
            if size==1: size=struct.unpack(">Q",f.read(8))[0]
            if size==0: size=file.stat().st_size-start
            assert 8<=size<=file.stat().st_size-start
            result[kind.decode("ascii")]=start
            f.seek(start+size)
    assert result["ftyp"]==0 and result["moov"]<result["mdat"]
    return result

def subtitles():
    for i,lang in enumerate(["ko","en"]):
        sr=(OUTPUT/(SUBS+lang+".srt")).read_text().strip()
        data=ffv("-i",FINAL,"-map",f"0:s:{i}","-f","srt","-").decode().replace("\r","").strip()
        assert data==sr,f"{lang} text or timing changed"
        cues=sr.split("\n\n")
        vtt=(OUTPUT/(SUBS+lang+".vtt")).read_text().strip().split("\n\n")
        assert vtt.pop(0)=='WEBVTT' and len(cues)==len(vtt)==93==z['subtitleTracks'][i]['cues']
        assert ' '.join(' '.join(c.splitlines()[2:]) for c in cues)==' '.join(s[lang] for s in z["steps"])
        for a,b in zip(cues,vtt,strict=True):
            n,clock,*lines=a.splitlines()
            assert b.splitlines()==[clock.replace(',','.'),*lines]
            assert 1<=len(lines)<=2 and max(map(len,lines))<=42
        if lang=='en':
            orig=pinned(TOUR/"video-en-v3-daniel"/"werkschaft-tour-en-en.srt",EN_SRT).decode().strip().split("\n\n")
            assert all(a.splitlines()[2:]==b.splitlines()[2:] for a,b in zip(cues,orig,strict=True))
        print(lang,len(cues),"SRT and WebVTT match mov_text exactly")

def verify():
    expected=verify_intake()
    payloads=load(QA/"payloads.json")
    assert payloads["sha256"]==digest(FINAL)
    info=probev(FINAL,"-show_format","-show_streams")
    save(QA/"ffprobe.json",info)
    vs,au,ko,en=info["streams"]
    assert vs["codec_name"]=="h264" and vs["profile"]=="High" and vs["pix_fmt"]=="yuv420p"
    assert (vs["width"],vs["height"])==(1920,1080) and vs["field_order"]=="progressive"
    assert vs["avg_frame_rate"]==vs["r_frame_rate"]=="30/1" and vs["time_base"]=="1/30000"
    assert vs["color_space"]==vs["color_transfer"]==vs["color_primaries"]=="bt709" and vs["color_range"]=="tv"
    assert au["codec_name"]=="aac" and au["profile"]=="LC" and au["channels"]==2 and au["sample_rate"]=="48000"
    assert [s["tags"]["language"] for s in (au,ko,en)]==["kor","kor","eng"]
    assert ko["codec_name"]==en["codec_name"]=="mov_text"
    assert ko["disposition"]["default"]==1 and en["disposition"]["default"]==0
    assert vs["start_pts"]==au["start_pts"]==0
    vtime=vs["duration_ts"]*Fraction(vs["time_base"])
    atime=au["duration_ts"]*Fraction(au["time_base"])
    assert vtime==Fraction(10195,30)
    delta=round(float(atime-vtime)*1000,6)
    assert abs(delta)<=25
    atom=atoms(FINAL)
    print("H.264 High progressive 1920x1080 30p BT.709 TV, AAC-LC stereo 48k, mov_text kor/eng",atom)
    print("Duration video, audio, MP4, delta ms",float(vtime),float(atime),info["format"]["duration"],delta)
    v=packets(FINAL,'v')
    a=packets(FINAL,'a',True)
    assert len(v)==int(vs["nb_frames"])==z["totalFrames"]==10195
    assert sorted(p["pts"] for p in v)==list(range(0,len(v)*1000,1000))
    assert all(p["dts"]==(i-2)*1000 and p["duration"]==1000 for i,p in enumerate(v))
    assert all(p["pts"]==p["dts"]==(i-1)*1024 for i,p in enumerate(a))
    assert all(p["duration"]==1024 for p in a[:-1]) and 0<a[-1]["duration"]<=1024
    assert a[-1]["pts"]+a[-1]["duration"]==au["duration_ts"]
    def signature(p):
        return [(e["pts"],e["dts"],e["data_hash"]) for e in p]
    assert signature(a)==signature(packets(OUTPUT/AAC,"a",True))
    assert payload(FINAL,"a")==payloads["audio"]
    print(len(v),"frame timestamps,",len(a),"audio packet hashes and clocks verified")
    cues=[]
    with wave.open(str(OUTPUT/WAV)) as w:
        assert (w.getnframes(),w.getnchannels(),w.getframerate(),w.getsampwidth())==(len(v)*1600,2,48000,3)
        for i,c in enumerate(z["chapters"]):
            proof=load(QA/f"capture-{i}.json")
            assert proof==dict(sha=expected["document.html"],errors=[],frames=c["frameCount"])
            frame=c["startFrame"]
            assert "K" in v[frame]["flags"] and v[frame]["pts"]==frame*1000
            assert frame==z["steps"][c["firstStep"]]["startFrame"] and c["endFrame"]==z["steps"][c["lastStep"]]["endFrame"]
            assert c["voiceOffsetSamples"]==frame*1600+c["leadSamples"]
            with wave.open(str(OUTPUT/c["audioFile"])) as ch:
                assert ch.getnframes()==c["frameCount"]*1600 and w.tell()==frame*1600
                buf=ch.readframes(ch.getnframes())
                assert buf==w.readframes(ch.getnframes())
                assert not any(buf[:6*c["leadSamples"]]) and not any(buf[-6*c["tailSamples"]:])
            data=load(OUTPUT/c["wordFile"])
            assert data["timeScale"]==c["tempo"]==1.0
            for cue in data["cues"]:
                shift=sum(p["addedSamples"] for p in c["pauseEdits"] if p["afterStep"]<cue["step"])
                for side in ["Start","End"]:
                    assert cue[side.lower()+"Sample"]==c["voiceOffsetSamples"]+cue["source"+side+"Ms"]*48+shift
                cues.append(cue)
        assert w.tell()==w.getnframes()
    assert len(cues)==110 and all(a["endSample"]<=b["startSample"] for a,b in zip(cues,cues[1:]))
    changes=[]
    for i,s in enumerate(z["steps"]):
        ck=load(QA/f"step-{i}.json")
        assert ck["step"]==i and ck["frames"]==s["frameCount"]==len(frames_for(i)) and ck["changes"]>1
        section=[c for c in cues if c["step"]==i]
        assert s["speechStartMs"]==section[0]["startMs"] and s["speechEndMs"]==section[-1]["endMs"]
        changes.append(ck["changes"])
    print("Motion on 76 steps, runs",sum(changes),"minimum",min(changes))
    live=load(QA/"dictation.json")
    words=dictation(live)
    assert [x['count'] for x in live]==[x['count'] for x in load(QA/"preflight.json")['dict']]
    subtitles()
    for name in POSTERS:
        stream,=probev(VROOT/name,"-show_streams")["streams"]
        assert stream["codec_name"]=="mjpeg" and (stream["width"],stream["height"])==(1920,1080)
    assert digest(VROOT/POSTERS[0])==digest(VROOT/POSTERS[1])==load(QA/"pictures.json")["poster"]
    measured=ebu("-i",FINAL)
    print("Mux EBU R128",measured)
    assert measured[0]==-16 and measured[1]<=-2.3 and measured==z["audio"]["aacEbuLufsTruePeakLra"]
    ffv("-i",FINAL,"-map","0:v","-map","0:a","-threads","2","-f","null","-")
    print("Full video and audio decode passed")
    z.update(status="final",documentSha256=expected["document.html"],posterFile=POSTERS[0],posterFrame=POSTER_FRAME,
             captionTiming="Both tracks use measured Korean phrase boundaries. The English v3 lines are unchanged.")
    z['video']=dict(file=MOVIE,sha256=digest(FINAL),bytes=FINAL.stat().st_size,width=1920,height=1080,
        codec="H.264 High",crf=18,preset="medium",pixelFormat="yuv420p",color="BT.709",range="tv",
        faststart=True,bitRate=int(vs['bit_rate']),motionSteps=len(changes),videoFrames=len(v),
        videoDurationSeconds=float(vtime),containerDurationSeconds=float(info["format"]["duration"]))
    z["audio"].update(mp4Bitrate=int(au["bit_rate"]),mp4DurationSeconds=float(atime),durationDeltaMs=delta,
                      mp4EbuLufsTruePeakLra=measured)
    z["steps"][72]["wordAppearanceFrames"]=[x["firstFrame"] for x in words]
    save(VROOT/SYNC,z)
    save(QA/"verified.json",dict(audioPackets=len(a),sampleEnd=a[-1]["duration"],runs=sum(changes),minimum=min(changes),
             words=words,atoms=atom,sha=digest(FINAL),sync=digest(VROOT/SYNC)))
    print(z["video"])

if __name__=="__main__":
    verify()
