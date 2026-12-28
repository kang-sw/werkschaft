"""Frame-exact cuts at unity motion and audio speed. All ranges half-open."""
from base import *
from measure import reviewed

def phrase_lock(ms_list,voice_sample,cut):
    local=[voice_sample+t*48-cut*SPF for t in ms_list]
    assert local[0]>0
    # Round down so an onset just before a frame never slips past that frame.
    at=[t//48 for t in local]
    # The deck reveals a span on the first frame strictly after the offset.
    shown=[(math.floor(t*FPS/1000)+1)*SPF for t in at]
    assert all(abs(frame-t)<=SPF for frame,t in zip(shown,local))
    sync=dict(prefix="/lead-tune ",words=[dict(text=span,atMs=t) for span,t in zip(SPANS,at)])
    ref=at[-1]+680
    snd=ref+440
    rep=snd+260
    return dict(voiceSync=sync,refineMs=ref,sendMs=snd,replyMs=rep,visualSettleMs=rep+800,
                sourceSpanOnsetsMs=ms_list,firstVisibleFrame=[cut+f//SPF for f in shown])

def schedule(section,marks,n,origin,final):
    first=origin*SPF+LEAD
    on=[first+m["onsetMs"]*48 for m in marks]
    # Preserve continuous chapter reads. Let shorter cuts borrow adjacent
    # quiet time and accelerate only their visual clock where still necessary.
    lead={5:320,6:255,7:90,35:260,37:270,38:95,41:320,42:135,72:214}
    starts=[origin]+[round((v-lead.get(x["step"],180)*48)/SPF) for v,x in zip(on[1:],section[1:])]
    result=[]
    pauses=[]
    shift=0
    for k,(r,m) in enumerate(zip(section,marks)):
        j=r["step"]
        cut=starts[k]+shift
        if k and result[-1]["step"]==72:
            required=result[-1]["endFrame"]
            latest=math.floor((on[k]-45*48)/SPF)+shift
            if required>latest:
                extra=required-cut
                pauses.append(dict(afterStep=j-1,addedSamples=extra*SPF))
                shift+=extra
                cut+=extra
            else:
                cut=max(cut,required)
        if k:
            cut=max(cut,math.ceil(result[-1]["speechEndMs"]*FPS/1000))
            result[-1]["endFrame"]=cut
        offset=first+shift*SPF
        info=dict(step=j,localStep=r["localStep"],chapter=r["chapter"],startFrame=cut,
                  sourceCharStart=m["sourceCharStart"],sourceCharEnd=m["sourceCharEnd"],
                  sourceApiStartMs=m["apiStartMs"],sourceOnsetMs=m["onsetMs"],sourceEndMs=m["endMs"],
                  speechStartMs=ms(offset+m["onsetMs"]*48),speechEndMs=ms(offset+m["endMs"]*48),
                  nominalHoldMs=r["defaultHoldMs"],visualSettleMs=r["settleMs"],motionRate=1.0,
                  **{lang:r[lang] for lang in ("ja","spokenJa","en","ko")})
        if j==72:
            m72=m
            info.update(phrase_lock(m["spanOnsetsMs"],offset,cut))
        margin=400 if j==72 else 0
        info["endFrame"]=cut+math.ceil((info["visualSettleMs"]+margin)*FPS/1000)+1
        result.append(info)
    total=LEAD+n+shift*SPF
    last=max(result[-1]["endFrame"],origin+math.ceil((total+(60960 if final else 21360))/SPF))
    result[-1]["endFrame"]=last
    for x in result:
        a,b=x["startFrame"],x["endFrame"]
        assert a<b and frame_ms(a)<=x["speechStartMs"]<x["speechEndMs"]<=frame_ms(last)+1
        x.update(frameCount=b-a,videoHoldMs=round((b-a)*1000/FPS,3))
        if x["step"]==72:
            assert (b-a-1)*1000>=FPS*(x["visualSettleMs"]+400)
            x["sourceSpanApiMs"]=m72["spanApiMs"]
            x["spanEvidence"]=m72["evidence"]
        else:
            elapsed=(b-a-1)*1000/FPS
            padding=60 if x["step"]<=15 else 110
            x["motionRate"]=max(1.0,math.ceil((x["visualSettleMs"]+padding)*1e6/elapsed)/1e6)
            assert elapsed*x["motionRate"]>=x["visualSettleMs"]
        assert x["speechEndMs"] <= frame_ms(b), x
    return result,pauses,last,(last-origin)*SPF-total

def insert(a,pauses,marks):
    for p in pauses:
        j=p["afterStep"]
        lo=marks[j]["endMs"]
        hi=marks[j+1]["onsetMs"]
        assert hi-lo>=12,(j,lo,hi,"Review quiet point")
        mid=(lo+hi)//2
        # 10 ms neighbourhood must be quiet and the splice itself below -80 dB.
        def peak(t):
            return max(map(abs,a[(t-5)*96:(t+5)*96]))
        t=min(range(lo+5,hi-4),key=lambda t:peak(t)*(1+abs(t-mid)/100))
        k=min(range((t-4)*48,(t+4)*48),key=lambda u:max(map(abs,a[2*u-2:2*u+2])))
        seam=max(map(abs,a[2*k-2:2*k+2]))
        assert peak(t)<0.001 and seam<0.0001,(j,t,db(peak(t)),db(seam))
        p.update(sourceSample=k,sourceSeconds=k/HZ,peakDbfs=db(peak(t)),seamDbfs=db(seam))
    for p in reversed(pauses):
        k=p["sourceSample"]*2
        a[k:k]=array.array("f",[0.0])*(2*p["addedSamples"])
    return a

def characters(rows,tokens,n,offset,pauses):
    out=[]
    def project(t):
        s=sample(t,n)
        return ms(s+offset+sum(p["addedSamples"] for p in pauses if p["sourceSample"]<=s))
    for row in rows:
        start,end=row["sourceCharStart"],row["sourceCharEnd"]
        assert start==len(out)
        segment=tokens[start:end]
        assert katakana("".join(t["text"] for t in segment))==katakana(row["spokenJa"])
        for token,label in zip(segment,row["spokenJa"]):
            a,b=token["start"],token["end"]
            out.append(dict(step=row["step"],text=label,sourceText=token["text"],sourceStart=a,sourceEnd=b,
                            startMs=project(a),endMs=project(b)))
    assert len(out)==len(tokens)
    return out

def run():
    signed=go_lock()
    marks=reviewed(load(QA/"reviewed.json"))
    rows=script()["steps"]
    frame=0
    chapters=[]
    steps=[]
    for i,pick in enumerate(signed["selected"],1):
        stem=take(i,pick["take"])
        raw=stem.with_suffix(".f32")
        assert sha(raw)==pick["pcmSha256"] and sha(stem.with_suffix(".json"))==pick["timestampsSha256"]
        tokens=load(stem.with_suffix(".json"))
        n=pick["samples"]
        sub=group(i,rows)
        g=group(i,marks)
        assert g[-1]["endMs"]*48<=n
        timeline,pauses,end,tail=schedule(sub,g,n,frame,i==8)
        audio=insert(source_pcm(raw),pauses,marks)
        assert len(audio)//2==n+sum(p["addedSamples"] for p in pauses)
        assert LEAD+len(audio)//2+tail==(end-frame)*SPF
        path=HERE/(cname(i)+".read.f32")
        with path.open("wb") as f:
            audio.tofile(f)
        c=dict(id=cname(i),chapter=sub[0]["chapter"],firstStep=sub[0]["step"],lastStep=sub[-1]["step"],
               startFrame=frame,endFrame=end,frameCount=end-frame,startSeconds=round(frame/FPS,6),
               videoSeconds=round((end-frame)/FPS,6),nominalMs=sum(r["defaultHoldMs"] for r in sub),
               sourceSeconds=n/HZ,sourceSamples=n,sourceSha256=pick["mp3Sha256"],sourceApiChars=len(tokens),
               voiceSeconds=len(audio)/(2*HZ),voiceOffsetSamples=frame*SPF+LEAD,leadSamples=LEAD,
               tailSamples=tail,audioSamples=(end-frame)*SPF,tempo=1.0,selectedPass=pick["take"],
               apiChars=[r["characters"] for r in ledger() if r["chapter"]==i],pauseEdits=pauses,
               characterFile=f"chapters/{cname(i)}.json",audioFile=f"chapters/{cname(i)}.wav")
        chars=characters(timeline,tokens,n,c["voiceOffsetSamples"],pauses)
        c["clampedEndpoints"]=sum(v<0 or v>n/HZ for t in tokens for v in (t["start"],t["end"]))
        save(MASTER/c["characterFile"],dict(chapter=c["chapter"],sourceSha256=c["sourceSha256"],
             sourceUnit="Seconds from original Lily take",timelineUnit="Milliseconds from film start",
             sourceSeconds=n/HZ,timeScale=1.0,voiceOffsetSamples=c["voiceOffsetSamples"],
             pauseEdits=pauses,characters=chars,steps=timeline))
        print(c["id"],c["sourceSeconds"],c["videoSeconds"],c["clampedEndpoints"],pauses)
        chapters.append(c)
        steps.extend(timeline)
        frame=end
    assert len(steps)==76 and len(chapters)==8
    assert all(a["endFrame"]==b["startFrame"] and a["speechEndMs"]<=b["speechStartMs"] for a,b in zip(steps,steps[1:]))
    z=dict(revision="ja-v3-lily",sourceRevision="3.0",preTtsDocumentSha256=SOURCE,
           fps=FPS,totalFrames=frame,durationSeconds=round(frame/FPS,6),audioRate=HZ,samplesPerFrame=SPF,
           nominalMs=sum(c["nominalMs"] for c in chapters),api=signed["api"],
           selectedCharacters=signed["selectedCharacters"],chapters=chapters,steps=steps)
    save(SYNC,z)
    print(frame,z["durationSeconds"],steps[72])

if __name__=="__main__":
    run()
