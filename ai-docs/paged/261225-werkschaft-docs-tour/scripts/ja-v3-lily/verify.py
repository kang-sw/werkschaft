"""Compare chapter evidence, locked text and source packet timing to the final movie."""
from stage2 import *
import lock,subtitles
locked()
doc=(D/"document.html").read_text()
manifest=load(D/"narration-manifest.json")
assert lock.check(doc,manifest,script(),z,syntax=True)==21
assert sha(OUT)==load(CHECKS/"colours.json")["sha"]
hash_mp4=sha(OUT)
info=inspect("-show_streams","-show_format",OUT)
save(CHECKS/"ffprobe.json",info)
video,audio,*cc=info["streams"]
assert len(cc)==3
assert (video["codec_name"],video["profile"],video["pix_fmt"],video["field_order"])==("h264","High","yuv420p","progressive")
assert (video["width"],video["height"],video["time_base"])==(1920,1080,"1/30000")
assert video["avg_frame_rate"]==video["r_frame_rate"]=="30/1"
assert video["color_space"]==video["color_transfer"]==video["color_primaries"]=="bt709"
assert video["color_range"]=="tv"
assert (audio["codec_name"],audio["profile"],audio["channels"],audio["sample_rate"])==("aac","LC",2,"48000")
assert audio["tags"]["language"]=="jpn" and audio["time_base"]=="1/48000"
assert int(audio["duration_ts"])==z["audio"]["samples"]==17_980_800
assert float(video["start_time"])==float(audio["start_time"])==0
assert float(video["duration"])==float(audio["duration"])==374.6
assert int(info["format"]["size"])==OUT.stat().st_size
assert all(s["codec_name"]=="mov_text" for s in cc)
assert [s["tags"]["language"] for s in cc]==[x[1] for x in TRACKS]
assert [s["tags"]["handler_name"] for s in cc]==[x[2] for x in TRACKS]
assert [s["disposition"]["default"] for s in cc]==[1,0,0]
with OUT.open("rb") as f:
    import struct
    boxes=[]
    while b:=f.read(8):
        n,kind=struct.unpack(">I4s",b)
        if n==1:
            n=struct.unpack(">Q",f.read(8))[0]
            n-=8
        assert n>=8
        boxes.append(kind)
        f.seek(n-8,1)
    assert boxes.index(b"moov")<boxes.index(b"mdat")

def packets(path,sel):
    return inspect("-select_streams",sel,"-show_packets","-show_data_hash","sha256",
                   "-show_entries","packet=pts,dts,duration,flags,data_hash",path)["packets"]
def sig(p):
    return [(x["pts"],x["dts"],x["duration"],x["data_hash"]) for x in p]
v=packets(OUT,"v:0")
a=packets(OUT,"a:0")
assert len(v)==11238 and sorted(p["pts"] for p in v)==list(range(0,11238000,1000))
assert all(p["dts"]==(i-2)*1000 and p["duration"]==1000 for i,p in enumerate(v))
assert sig(a)==sig(packets(MASTER/AAC,"a:0"))
assert all(p["pts"]==p["dts"]==(i-1)*1024 for i,p in enumerate(a))
assert a[-1]["pts"]+a[-1]["duration"]==17_980_800
print("CFR and AAC timing verified",len(v),len(a))

pre=load(CHECKS/"preflight.json")
assert pre["signature"]==sha(SYNC) and len(pre["chapters"])==8
assert len(pre["measurements"])==10
combined=hashlib.sha256()
by_step={}
for k,c in enumerate(chapters):
    first,last=c["startFrame"],c["endFrame"]
    assert v[first]["pts"]==1000*first and "K" in v[first]["flags"]
    part=packets(ROOT/f"chapter-{k}.mp4","v:0")
    assert len(part)==c["frameCount"]==last-first
    assert [(p["pts"]+1000*first,p["dts"]+1000*first,p["data_hash"]) for p in part]==[
        (p["pts"],p["dts"],p["data_hash"]) for p in v[first:last]]
    assert c["firstStep"]==CUTS[k] and c["lastStep"]==CUTS[k+1]-1
    assert c["voiceOffsetSamples"]==first*SPF+c["leadSamples"]
    proof=load(CHECKS/f"capture-{k}.json")
    assert not proof["errors"] and proof["frames"]==last-first and proof["sha"]==sha(D/"document.html")
    assert proof["states"]==pre["chapters"][k]["states"]
    raw=ff("-i",MASTER/c["audioFile"],"-f","s24le","-")
    assert len(raw)==(last-first)*SPF*6
    assert not any(raw[:6*c["leadSamples"]]) and not any(raw[-6*c["tailSamples"]:])
    combined.update(raw)
    data=load(MASTER/c["characterFile"])
    assert data["steps"]==group(k+1,rows) and data["timeScale"]==c["tempo"]==1
    chars=data["characters"]
    assert len(chars)==c["sourceApiChars"]
    assert data["pauseEdits"]==c["pauseEdits"]
    for token in chars:
        for sourceKey,msKey in (("sourceStart","startMs"),("sourceEnd","endMs")):
            tick=sample(token[sourceKey],c["sourceSamples"])
            shift=sum(p["addedSamples"] for p in c["pauseEdits"] if tick>=p["sourceSample"])
            assert token[msKey]==ms(c["voiceOffsetSamples"]+tick+shift)
        assert token["startMs"]<=token["endMs"]
    for r in data["steps"]:
        j=r["step"]
        by_step[j]=chars
        seg=chars[r["sourceCharStart"]:r["sourceCharEnd"]]
        assert all(w["step"]==j for w in seg)
        assert "".join(w["text"] for w in seg)==r["spokenJa"]
        assert katakana("".join(w["sourceText"] for w in seg))==katakana(r["spokenJa"])
assert combined.hexdigest()==z["audio"]["pcmSha256"]
assert sum(c["sourceApiChars"] for c in chapters)==z["selectedCharacters"]==2155
motion=[]
for j,r in enumerate(rows):
    assert r["startFrame"]==(rows[j-1]["endFrame"] if j else 0) and r["step"]==j
    assert frame_ms(r["startFrame"])<=r["speechStartMs"]<r["speechEndMs"]<=frame_ms(r["endFrame"])
    check=load(CHECKS/f"step-{j}.json")
    assert check["step"]==j and check["frames"]==r["frameCount"] and check["motionRate"]==r["motionRate"]
    assert (r["frameCount"]-1)*1000/FPS*r["motionRate"]>=r["visualSettleMs"]
    motion.append(check["changes"])
assert min(motion)>1
states=load(CHECKS/"dictation.json")
assert [s["count"] for s in states]==[0,1,2,3,4,5,6,7,7]
assert states[-1]["frame"]==192 and states[-1]["reply"]==1
assert [s["global"] for s in states[1:-1]]==r72["firstVisibleFrame"]
for w,s,t in zip(r72["voiceSync"]["words"],states[1:-1],r72["sourceSpanOnsetsMs"]):
    assert t*48+chapters[7]["voiceOffsetSamples"]==w["atMs"]*48+r72["startFrame"]*SPF
    assert 0<s["ms"]-w["atMs"]<=1000/30+.001
assert r72["visualSettleMs"]==5992 and r72["videoHoldMs"]-5992>=400

tracks=subtitles.tracks(rows,by_step)
for i,(short,code,title) in enumerate(TRACKS):
    prefix=MASTER/f"werkschaft-tour-ja-{short}"
    extracted=ff("-i",OUT,"-map",f"0:s:{i}","-f","srt","-").decode().replace("\r","").strip()
    cues=tracks[short]
    assert len(cues)==z["subtitleTracks"][i]["cues"]==[108,93,76][i]
    assert extracted==prefix.with_suffix(".srt").read_text().strip()==subtitles.render(cues,False).strip()
    assert prefix.with_suffix(".vtt").read_text()==subtitles.render(cues,True)
    assert all(max(map(len,text.splitlines()))<=42 for _,_,text in cues)
    print("Subtitle text and timing verified",title,len(cues))
pictures=load(CHECKS/"picture-frames.json")
assert pictures==dict(hash=hash_mp4,steps=keyframes(),special=spotframes(),poster=11232)
p=probe(DRAFT/POSTERS[0])[0]
assert (p["width"],p["height"])==(1920,1080)
assert sha(DRAFT/POSTERS[0])==sha(DRAFT/POSTERS[1])
r128=master.ebu(OUT)
assert r128==z["audio"]["aacEbuLufsTruePeakLra"] and r128[0]==-16 and r128[1]<=-2.3
assert master.ebu(MASTER/WAV)==z["audio"]["masterWavEbuLufsTruePeakLra"]
ff("-xerror","-threads","2","-i",OUT,"-map","0:v:0","-map","0:a:0","-f","null","-")
assert sha(OUT)==hash_mp4
z["video"]=dict(width=1920,height=1080,codec="H.264 High",pixelFormat="yuv420p",color="BT.709",range="tv",
    preset="medium",crf=18,faststart=True,bitRate=int(video["bit_rate"]),motionSteps=len(motion),posterFrame=11232)
z["audio"].update(bitRate=int(audio["bit_rate"]),mp4DurationSeconds=float(audio["duration"]),durationDeltaMs=0)
z["captionTiming"]="Japanese and English use aligned Japanese phrase boundaries. Korean follows the speech interval of each step."
r72["wordAppearanceFrames"]=[s["global"] for s in states[1:-1]]
save(DRAFT/SYNC.name,z)
save(CHECKS/"verified.json",dict(hash=hash_mp4,manifest=sha(DRAFT/SYNC.name),videoPackets=len(v),
     audioPackets=len(a),audioR128=r128,minMotion=min(motion),pictureRuns=sum(motion)))
print("Verified full decode, sync, motion, BT.709, captions and posters",hash_mp4)
