"""Beat 1 offline rehearsal. No network, audio production, publishing or credential code."""
from base import *
import lock
import timing
import subtitles
from measure import reviewed, candidates

def simulate():
    baseline()
    for p in sorted(HERE.glob("*.py")):
        compile(p.read_text(),str(p),"exec")
    assert not ledger() and not MARK.exists()
    rows=script()["steps"]
    frame=0
    steps=[]
    marks=[]
    by_step={}
    edits=[]
    for i in range(1,9):
        base=60
        chars=[]
        section=group(i,rows)
        for r in section:
            j=r["step"]
            first=len(chars)
            for c in r["spokenJa"]:
                chars.append(dict(text=c,start=base/1000,end=(base+140)/1000))
                base+=140
            onset=round(chars[first]["start"]*1000)
            data=dict(step=j,sourceCharStart=first,sourceCharEnd=len(chars),
                      onsetMs=onset,endMs=base,apiStartMs=onset,checkAudio=False)
            if j==72:
                data["spanOnsetsMs"]=[onset+140*len("".join(SPANS[:k])) for k in range(7)]
            marks.append(data)
            base+=280
        n=base*48
        chars[-1]["end"]+=1
        timeline,pauses,end,tail=timing.schedule(section,group(i,marks),n,frame,i==8)
        for p in pauses:
            p["sourceSample"]=(marks[p["afterStep"]]["endMs"]+100)*48
        assert LEAD+n+sum(p["addedSamples"] for p in pauses)+tail==(end-frame)*SPF
        c=timing.characters(timeline,chars,n,frame*SPF+LEAD,pauses)
        assert c[-1]["endMs"]==ms(end*SPF-tail)
        for r in section:
            by_step[r["step"]]=c
        frame=end
        steps.extend(timeline)
        edits.extend(pauses)
    reviewed(marks)
    assert any(p["afterStep"]==72 for p in edits)
    z=dict(steps=steps,totalFrames=frame)
    doc,m,s=lock.build(z)
    assert lock.check(doc,m,s,z,syntax=False)==21
    assert m["totalMs"]==s["stats"]["totalHoldMs"]==frame_ms(frame)
    for lang,cc in subtitles.tracks(steps,by_step).items():
        assert subtitles.render(cc,False).count(" --> ")==len(cc)==subtitles.render(cc,True).count(" --> ")
        print("rehearsal",lang,len(cc),"cues",max(len(x.splitlines()) for _,_,x in cc),"lines")
    assert subtitles.render(subtitles.companion(),True).count(" --> ")==76
    # Boundary and quiet-splice regression cases use only tiny in-memory arrays.
    assert candidates([-80]*14+[-37,-29,-29])[0][0]==70
    a=array.array("f",[0.0])*9600
    a[1]=a[-2]=0.25
    edit=[dict(afterStep=0,addedSamples=1600)]
    b=timing.insert(a,edit,[dict(endMs=10),dict(onsetMs=90)])
    assert len(b)==12800 and b[1]==b[-2]==0.25
    for rem in range(100):
        timing.phrase_lock([rem+k*300 for k in range(7)],LEAD,0)
    assert all(x["motionRate"]==1 for x in steps)
    baseline()
    assert not B.exists() and not V.exists() and not ledger() and not MARK.exists()
    print("Offline only. 76 synthetic step locks, 7 spans, endpoint clamps, quiet insertion,",
          "JSON/HTML parity, captions, 76 companion cues. No deployment or requests.")

if __name__=="__main__":
    simulate()
