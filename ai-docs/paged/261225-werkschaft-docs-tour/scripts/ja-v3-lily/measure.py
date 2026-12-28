"""Beat 3. Suggest boundaries from PCM, keeping API offsets separately.
Review the printed evidence and extracts before saving qa/reviewed.json.
"""
from base import *
from listen import clip

def bins(a,window_ms=5):
    width=96*window_ms
    return [db(max(map(abs,a[k:k+width]))) for k in range(0,len(a),width)]

def candidates(levels):
    # Audible attack after >=45 ms below -45 dB, confirmed in the following 30 ms.
    starts=[]
    quiet=12
    for k,v in enumerate(levels):
        if v < -45:
            quiet+=1
            continue
        if quiet>=9 and max(levels[k:k+6])>-36:
            starts.append((k*5,quiet*5))
        quiet=0
    return starts

def trace(levels,t):
    def bar(x):
        return " .:+#@"[sum(x>v for v in (-55,-45,-35,-25,-15))]
    center=round(t/5)
    return "".join(("|" if k==center else "")+
                   (bar(levels[k]) if 0<=k<len(levels) else " ")
                   for k in range(center-64,center+48))

def survey(pick,rows):
    i=pick["chapter"]
    stem=take(i,pick["take"])
    raw=stem.with_suffix(".f32")
    assert sha(raw)==pick["pcmSha256"] and sha(stem.with_suffix(".json"))==pick["timestampsSha256"]
    a=source_pcm(raw)
    n=len(a)//2
    chars=load(stem.with_suffix(".json"))
    starts=candidates(levels:=bins(a))
    idx=0
    found=[]
    for r in group(i,rows):
        j=r["step"]
        first=idx
        idx+=len(r["spokenJa"])
        assert "".join(c["text"] for c in chars[first:idx])==speech_input(i,pick["take"],r["spokenJa"])
        pos=ms(sample(chars[first]["start"],n))
        choices=[(x,q) for x,q in starts if abs(x-pos)<=550]
        onset=min(choices,key=lambda p:abs(p[0]-pos)-min(220,p[1])*0.22)[0] if choices else pos
        review=not choices or abs(pos-onset)>30 or len(choices)>1 or j==72
        print(f'{j:2} {pos:6} {onset:6} {"*" if review else " "}',trace(levels,pos),r["spokenJa"][:7],choices)
        item=dict(step=j,sourceCharStart=first,sourceCharEnd=idx,apiStartMs=pos,onsetMs=onset,
                  checkAudio=review,nearbyAttacks=choices)
        if j==72:
            k=first
            item["spanApiMs"]=[]
            for span in SPANS:
                tick=ms(sample(chars[k]["start"],n))
                item["spanApiMs"].append(tick)
                print(span,tick,trace(levels,tick))
                k+=len(span)
            assert k==idx
            item["spanOnsetsMs"]=[]
            clip(raw,"step72",max(0,pos-800),min(n//48,round(chars[idx-1]["end"]*1000)+1200))
            # 2 ms envelope and zero crossings distinguish frication and vowel attacks.
            with (QA/"step72-waveform.tsv").open("w") as report:
                print("ms\tpeakDbfs\tzeroCrossings",file=report)
                for tick in range(max(0,pos-800),min(n//48-2,round(chars[idx-1]["end"]*1000)+1200),2):
                    x=a[tick*96:(tick+2)*96:2]
                    zc=sum((v>0)!=(w>0) for v,w in zip(x,x[1:]))
                    print(tick,db(max(map(abs,x))),zc,sep="\t",file=report)
        found.append(item)
    assert idx==len(chars)
    for k,item in enumerate(found):
        begin=item["onsetMs"]
        limit=found[k+1]["onsetMs"] if k+1<len(found) else n//48
        end=limit//5
        while end*5>begin+60 and levels[end-1]<-45:
            end-=1
        item["endMs"]=min(limit,end*5)
        if item["checkAudio"] and item["step"]!=72:
            pos=item["apiStartMs"]
            clip(raw,f'step{item["step"]}',max(0,pos-800),min(n//48,pos+1300))
    return found

def reviewed(steps):
    assert len(steps)==76
    for j,item in enumerate(steps):
        assert item["step"]==j and 0<=item["onsetMs"]<item["endMs"]
        if j+1 not in CUTS:
            assert item["endMs"]<=steps[j+1]["onsetMs"]
        if item["checkAudio"] or abs(item["onsetMs"]-item["apiStartMs"])>30:
            assert item.get("audioNote"),f"Review step {j} against audio()"
    spans=steps[72]["spanOnsetsMs"]
    assert len(spans)==7 and spans[0]==steps[72]["onsetMs"]
    assert all(a<b for a,b in zip(spans,spans[1:])) and spans[-1]<steps[72]["endMs"]
    return steps

if __name__=="__main__":
    signed=go_lock()
    rows=script()["steps"]
    measured=[v for pick in signed["selected"] for v in survey(pick,rows)]
    save(QA/"proposed.json",measured)
    print("Review flagged steps",[r["step"] for r in measured if r["checkAudio"]])
